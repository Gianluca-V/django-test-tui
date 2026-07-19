"""Embedded pytest plugin implementing the NDJSON event protocol via
pytest's own hooks -- the pytest-side counterpart of
``runnershim.runner.NDJSONRunner`` (Django).

Registered via ``-p <pkg>.plugin`` (see ``engine.PytestInvocation``), which
makes pytest import this MODULE and treat its top-level ``pytest_*``
functions as plugin hooks directly (no ``pluginmanager.register()`` call
needed) -- so module-level state (``_state`` below) is safe: pytest spawns
one fresh subprocess per invocation (collect-only or run), so this module
is only ever imported once per process.

Scope note (PR2b): this module implements outcome mapping, subtests,
collectonly-gated ``suite_built``/``collect_item``/``collect_finish``
emission, AND ``pytest_collectreport``-driven collection-error synthesis (a
broken TEST MODULE's failed ``CollectReport`` -> a synthesized
``test_start``/``test_end{outcome:"error"}`` pair on a run pass, or a
``collect_error`` event on a collect-only pass, deduped per nodeid -- see
design: "pytest_collectreport(report)"). A broken ``conftest.py`` is a
SEPARATE failure mode handled entirely Go-side (see
``internal/runner/pytest_signature.go``): pytest raises
``ConftestImportFailure`` and exits before this plugin's hooks -- including
this one -- ever observe a single event, so there is nothing to synthesize
here for that case.
"""
import os
import sys

import pytest

from .capture import OutputCapture
from .precedence import _PRECEDENCE_INDEX, highest_precedence_outcome
from .protocol import EventEmitter

try:
    # pytest >= 8.4 vendors subtests support directly into core
    # (_pytest.subtests.SubtestReport) -- when present, this is what
    # actually flows through pytest_runtest_logreport even if the
    # standalone pytest-subtests package is ALSO installed (confirmed
    # empirically against a real pytest 9.1.1 + pytest-subtests
    # installation: pytest_subtests.plugin.SubTestReport objects are
    # constructed internally but never actually reach this hook -- core
    # pytest's own _pytest.subtests.SubtestReport instances do).
    from _pytest.subtests import SubtestReport as _SubTestReport
except ImportError:
    try:
        # Older pytest (< 8.4): subtests support comes ONLY from the
        # standalone pytest-subtests package's own report type.
        from pytest_subtests.plugin import SubTestReport as _SubTestReport
    except ImportError:  # pragma: no cover - neither subtests source installed
        _SubTestReport = None

try:
    from _pytest.skipping import xfailed_key as _XFAILED_KEY
except ImportError:  # pragma: no cover - private API relocated/removed
    _XFAILED_KEY = None

#: Module-level plugin state, set up in pytest_configure and torn down in
#: pytest_unconfigure. One pytest process = one invocation (collect-only OR
#: run, never both), so a module-level singleton is safe -- see this
#: module's docstring.
_state = None


def _outcome_from_report(report):
    """Map one pytest phase report (``report.when`` in
    setup/call/teardown, OR a ``SubTestReport`` whose ``when`` is always
    "call") to one of the 6-enum outcomes, per the design's per-phase
    table ("Outcome mapping (pytest report -> 6-enum)").

    Source of truth is pytest's own report.outcome/report.wasxfail, as set
    by _pytest.skipping.pytest_runtest_makereport -- never reconstructed
    from marker introspection alone. The one exception is strict-xpass
    disambiguation, which -- like pytest's own makereport hook -- reads
    item.stash[xfailed_key] (see _is_strict_xpass / our own
    pytest_runtest_makereport hookwrapper, which stashes the result onto
    the report as ``_ndjson_strict_xpass`` before this function ever sees
    it, since this function has no access to the originating item).
    """
    if report.when in ("setup", "teardown") and report.outcome == "failed":
        return "error"
    if report.outcome == "skipped":
        return "expected_failure" if hasattr(report, "wasxfail") else "skip"
    if report.outcome == "passed":
        return "unexpected_success" if hasattr(report, "wasxfail") else "pass"
    if report.outcome == "failed":
        if getattr(report, "_ndjson_strict_xpass", False):
            return "unexpected_success"
        return "fail"
    return "pass"  # pragma: no cover - defensive: pytest reports are always one of the above


def _is_strict_xpass(item, call):
    """True iff (item, call) represents a strict-xfail-forced failure: the
    call itself raised nothing, but item was marked
    @pytest.mark.xfail(strict=True) and unexpectedly passed -- pytest
    reports this identically to a genuine failure (outcome=="failed", no
    wasxfail), so the only way to tell them apart is the same private xfail
    marker state pytest_runtest_makereport itself consults."""
    if call.excinfo is not None:
        return False  # the call actually raised -> genuine failure, not xpass
    xfailed = _get_xfailed(item)
    return bool(xfailed is not None and getattr(xfailed, "strict", False))


def _get_xfailed(item):
    """Read the xfail marker evaluation pytest stashed on item during
    pytest_runtest_setup -- item.stash[xfailed_key] on pytest's public
    Stash API (pytest >= 7), falling back to item._store[xfailed_key] for
    older pinned versions (see design's Open Questions)."""
    if _XFAILED_KEY is None:
        return None
    stash = getattr(item, "stash", None)
    if stash is not None:
        try:
            return stash.get(_XFAILED_KEY, None)
        except Exception:  # pragma: no cover - defensive against API drift
            pass
    store = getattr(item, "_store", None)
    if store is not None:  # pragma: no cover - only reached on older pytest
        try:
            return store.get(_XFAILED_KEY, None)
        except Exception:
            pass
    return None


def _format_longrepr(report):
    if not report.longrepr:
        return None
    return str(report.longrepr)


def _subtest_id(report):
    # Method name differs between core pytest's builtin SubtestReport
    # (_sub_test_description, private) and the standalone pytest-subtests
    # package's SubTestReport (sub_test_description, public) -- see
    # _SubTestReport's import fallback above.
    describe = getattr(report, "sub_test_description", None) or getattr(
        report, "_sub_test_description", None
    )
    description = describe() if describe is not None else ""
    return f"{report.nodeid} {description}"


def _pick_traceback(phase_outcomes, phase_tracebacks):
    """Return the traceback of the phase whose outcome has the highest
    aggregation precedence, e.g. call-fail + teardown-fail -> teardown's
    traceback wins (error outranks fail) -- see design's 3-phase
    aggregation section."""
    best_when, best_rank = None, -1
    for when, outcome in phase_outcomes.items():
        rank = _PRECEDENCE_INDEX.get(outcome, -1)
        if rank > best_rank:
            best_rank, best_when = rank, when
    if best_when is None:
        return None
    return phase_tracebacks.get(best_when)


_RUN_END_KEY_BY_OUTCOME = {
    "pass": "passed",
    "fail": "failed",
    "error": "errored",
    "skip": "skipped",
    "expected_failure": "expected_failures",
    "unexpected_success": "unexpected_successes",
}


def _item_kind(item):
    """Minimal node-kind classification for collect_item -- PR3 (structured
    discovery / Tree restructure) owns the full kind taxonomy
    (KindModule/KindClass/KindMethod/KindFunction); this is a deliberately
    small skeleton only sufficient for the collectonly-gating pytester
    tests in this slice."""
    return "method" if item.cls is not None else "function"


class _RunState:
    """Owns the NDJSON emitter + capture pipeline for one pytest process,
    and the 3-phase-per-nodeid accumulation needed to fold
    setup/call/teardown (+ subtests) into a single test_end -- the
    pytest-side counterpart of runnershim.result.NDJSONResult."""

    def __init__(self, emitter, stream, stdout_capture, stderr_capture, collectonly=False):
        self.emitter = emitter
        self._stream = stream
        self.stdout_capture = stdout_capture
        self.stderr_capture = stderr_capture
        self.collectonly = collectonly
        self._phase_outcomes = {}
        self._phase_durations = {}
        self._phase_tracebacks = {}
        self._subtest_outcomes = {}
        self._collect_errors_seen = set()
        self._run_counts = {key: 0 for key in _RUN_END_KEY_BY_OUTCOME.values()}

    @classmethod
    def start(cls, collectonly):
        # Reserve a private descriptor for protocol writes before anything
        # else touches stdout -- mirrors runnershim.runner.NDJSONRunner's
        # run_tests() setup exactly (same fd-dup pattern, same
        # capture.OutputCapture pipeline, same "run_start is the very
        # first emitted event" ordering).
        ndjson_fd = os.dup(1)
        stream = os.fdopen(ndjson_fd, "w", buffering=1, closefd=True)
        emitter = EventEmitter(stream)

        stdout_capture = OutputCapture(emitter, event_type="stdout", target_fd=1)
        stderr_capture = OutputCapture(emitter, event_type="stderr", target_fd=2)
        stdout_capture.start()
        stderr_capture.start()

        return cls(emitter, stream, stdout_capture, stderr_capture, collectonly=collectonly)

    def _flush_and_advance(self, new_id):
        # [JD-2] parity with runnershim.result.NDJSONResult: flush Python-
        # level buffered output for the outgoing test BEFORE the capture
        # pipeline's id advances, so output can never bleed/misattribute
        # across tests.
        sys.stdout.flush()
        sys.stderr.flush()
        self.stdout_capture.set_current_id(new_id)
        self.stderr_capture.set_current_id(new_id)

    def logstart(self, nodeid):
        self._flush_and_advance(nodeid)
        self.emitter.emit("test_start", id=nodeid)
        self._phase_outcomes[nodeid] = {}
        self._phase_durations[nodeid] = {}
        self._phase_tracebacks[nodeid] = {}
        self._subtest_outcomes[nodeid] = []

    def logfinish(self, nodeid):
        self._flush_and_advance(None)

    def add_subtest(self, report):
        outcome = _outcome_from_report(report)
        self._subtest_outcomes.setdefault(report.nodeid, []).append(outcome)

        fields = {
            "parent_id": report.nodeid,
            "subtest_id": _subtest_id(report),
            "outcome": outcome,
        }
        traceback_text = _format_longrepr(report)
        if outcome in ("fail", "error") and traceback_text:
            fields["traceback"] = traceback_text
        self.emitter.emit("subtest_end", **fields)

    def add_phase(self, report):
        outcome = _outcome_from_report(report)
        nodeid = report.nodeid

        self._phase_outcomes.setdefault(nodeid, {})[report.when] = outcome
        self._phase_durations.setdefault(nodeid, {})[report.when] = int(report.duration * 1000)
        traceback_text = _format_longrepr(report)
        if traceback_text:
            self._phase_tracebacks.setdefault(nodeid, {})[report.when] = traceback_text

        # pytest ALWAYS runs and reports teardown, even after a
        # skipped/failed setup -- see design: "3-phase -> one test_end
        # aggregation". teardown is therefore the correct (and only
        # reliable) point to finalize this nodeid's test_end.
        if report.when == "teardown":
            self._finish(nodeid)

    def _finish(self, nodeid):
        phase_outcomes = self._phase_outcomes.pop(nodeid, {})
        phase_durations = self._phase_durations.pop(nodeid, {})
        phase_tracebacks = self._phase_tracebacks.pop(nodeid, {})
        subtests = self._subtest_outcomes.pop(nodeid, [])

        # Composition with pytest-subtests: the 3-phase-derived "own
        # outcome" is one more candidate fed into the SAME precedence
        # table as every subtest outcome -- not a special case (see
        # design).
        candidates = list(phase_outcomes.values()) + subtests
        outcome = highest_precedence_outcome(candidates) if candidates else "pass"
        duration_ms = sum(phase_durations.values())
        self._run_counts[_RUN_END_KEY_BY_OUTCOME[outcome]] += 1

        fields = {"id": nodeid, "outcome": outcome, "duration_ms": duration_ms}
        traceback_text = _pick_traceback(phase_outcomes, phase_tracebacks)
        if traceback_text:
            fields["traceback"] = traceback_text
        self.emitter.emit("test_end", **fields)

    def record_collect_error(self, nodeid, traceback_text, collectonly):
        """Synthesize the NDJSON representation of one failed
        ``CollectReport`` (a broken test module, or -- on non-root
        directories only -- a broken ``conftest.py``, see module
        docstring), deduped per nodeid so a cascading failure (e.g. a
        broken package ``__init__.py`` failing every module nested under
        it) never synthesizes more than one error per distinct id (see
        design: "Dedup/scoping guard").

        On a collect-only pass, emits a single ``collect_error`` event
        instead -- no ``run_end`` invariant applies there (discovery has
        no pass/fail tally of its own)."""
        if nodeid in self._collect_errors_seen:
            return
        self._collect_errors_seen.add(nodeid)

        fields = {}
        if traceback_text:
            fields["traceback"] = traceback_text

        if collectonly:
            self.emitter.emit("collect_error", nodeid=nodeid, **fields)
            return

        self.emitter.emit("test_start", id=nodeid)
        self.emitter.emit("test_end", id=nodeid, outcome="error", **fields)
        self._run_counts["errored"] += 1

    def emit_run_end(self):
        self.emitter.emit("run_end", **self._run_counts)

    def stop(self):
        self.stdout_capture.stop()
        self.stderr_capture.stop()
        # Close the dup'd protocol-write descriptor last -- mirrors
        # runnershim.runner.NDJSONRunner's `finally: ... ndjson_stream.close()`.
        # On Windows this duplicate handle staying open past process exit
        # was observed (via a faulthandler thread-dump repro) to leave a
        # grandchild reader (e.g. a parent process's subprocess.communicate()
        # reading this process's own stdout pipe) blocked waiting for EOF
        # even after this process had otherwise finished -- closing it
        # explicitly, not just relying on process-exit cleanup, avoids that.
        self._stream.close()


@pytest.hookimpl(tryfirst=True)
def pytest_configure(config):
    global _state
    if config.option.capture != "no":
        raise pytest.UsageError(
            "django-test-tui pytest shim requires --capture=no (got %r); "
            "this should never happen when invoked via engine.PytestInvocation"
            % (config.option.capture,)
        )
    _state = _RunState.start(config.option.collectonly)
    # run_start is emitted FIRST -- before collection/setup -- mirroring
    # runnershim.runner.NDJSONRunner.run_tests()'s ordering (see design:
    # "Plugin hooks").
    _state.emitter.emit("run_start")


def pytest_unconfigure(config):
    global _state
    if _state is None:
        return
    _state.stop()
    _state = None


@pytest.hookimpl(trylast=True)
def pytest_collection_modifyitems(session, config, items):
    # trylast=True: runs AFTER pytest's own -k/-m/--lf deselection has
    # trimmed items, so len(items) here is the POST-deselection total (see
    # design: "suite_built total read post-deselection").
    if config.option.collectonly or _state is None:
        return
    _state.emitter.emit("suite_built", total=len(items))


def _collect_error_id(report):
    """Resolve the id a failed CollectReport is synthesized/deduped under
    -- ``report.nodeid`` [JD2: NOT ``report.location``, which is a
    TestReport-only concept and would be a mis-attribution risk here],
    falling back to ``report.fspath`` on the rare collector-level report
    where nodeid is empty."""
    if report.nodeid:
        return report.nodeid
    fspath = getattr(report, "fspath", None)
    return str(fspath) if fspath else "<unknown-collect-error>"


def pytest_collectreport(report):
    # A broken conftest.py at the ROOT never reaches this hook at all --
    # pytest aborts via ConftestImportFailure before collection starts,
    # with zero events emitted (see module docstring; handled entirely
    # Go-side). A broken conftest.py in a NON-root directory, or a broken
    # test module anywhere, DOES reach here as a normal failed
    # CollectReport and is synthesized like any other collection error.
    if _state is None or not report.failed:
        return
    _state.record_collect_error(_collect_error_id(report), _format_longrepr(report), _state.collectonly)


def pytest_collection_finish(session):
    # Mutual guard with pytest_collection_modifyitems above: collect_item/
    # collect_finish are gated on collectonly being True, so a normal run
    # pass never sees them, exactly as suite_built never leaks into a
    # collect-only pass (see design: "Mutual guard summary").
    config = session.config
    if not config.option.collectonly or _state is None:
        return
    for item in session.items:
        _state.emitter.emit("collect_item", id=item.nodeid, kind=_item_kind(item))
    _state.emitter.emit("collect_finish", total=len(session.items))


def pytest_runtest_logstart(nodeid, location):
    if _state is None:
        return
    _state.logstart(nodeid)


def pytest_runtest_logfinish(nodeid, location):
    if _state is None:
        return
    _state.logfinish(nodeid)


def pytest_runtest_logreport(report):
    if _state is None:
        return
    # MUST isinstance-check SubTestReport FIRST: it carries when=="call"
    # and would otherwise be misrouted into the parent's own phase
    # accumulator, corrupting its state (see design: "Plugin hooks").
    if _SubTestReport is not None and isinstance(report, _SubTestReport):
        _state.add_subtest(report)
        return
    _state.add_phase(report)


def pytest_sessionfinish(session, exitstatus):
    if session.config.option.collectonly or _state is None:
        return
    _state.emit_run_end()


@pytest.hookimpl(hookwrapper=True)
def pytest_runtest_makereport(item, call):
    # Reads the SAME private state pytest's own
    # _pytest.skipping.pytest_runtest_makereport reads, to disambiguate a
    # strict-xpass-forced failure (outcome=="failed", no wasxfail, call
    # raised nothing) from a genuine failure -- see design: "Disambiguating
    # strict-xpass from a genuine failure". Stashes the result onto the
    # report itself (rather than keyed by nodeid in _state, which doesn't
    # exist yet during collection-time report construction edge cases) so
    # _outcome_from_report can read it with no item/call access of its own.
    outcome = yield
    report = outcome.get_result()
    if report.when == "call" and report.outcome == "failed" and not hasattr(report, "wasxfail"):
        report._ndjson_strict_xpass = _is_strict_xpass(item, call)
