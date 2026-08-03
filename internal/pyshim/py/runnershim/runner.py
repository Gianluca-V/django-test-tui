"""Django ``--testrunner`` entrypoint: ``NDJSONRunner``.

This is the ONLY module in this package with a hard Django dependency (it
subclasses ``django.test.runner.DiscoverRunner``). It is injected into a
target Django project via PYTHONPATH + ``--testrunner=<pkg>.NDJSONRunner``
(see the Go-side ``pyshim.Extract`` / ``pyshim.BuildPYTHONPATH`` /
``pyshim.TestRunnerArg``); it is never imported by ``protocol``/
``capture``/``result``, so those remain importable and unit-testable
without Django installed.

Integration-verified in PR1b (see
``internal/runner/django_e2e_test.go``): a real venv, real Django
install, and a minimal fixture project are used to spawn a genuine
``manage.py test --testrunner=...`` run through this shim end-to-end.
That verification caught and fixed two real bugs not visible from static
review alone: (1) the ``--testrunner`` value must include the ``.runner``
submodule segment explicitly (``pyshim.TestRunnerArg``), since this
package's ``__init__.py`` deliberately does not re-export ``NDJSONRunner``;
(2) ``DiscoverRunner.build_suite()`` no longer accepts ``extra_tests`` as a
second positional argument in modern Django. The event-protocol and
capture-pipeline logic this module delegates to (``result.NDJSONResult``,
``capture.OutputCapture``, ``protocol.EventEmitter``) is separately
unit-tested (see ../tests/) independent of any real Django installation.
"""
import os

from django.test.runner import DiscoverRunner

from .capture import OutputCapture
from .protocol import EventEmitter
from .result import NDJSONResult


class NDJSONRunner(DiscoverRunner):
    """Django test runner that streams the full NDJSON event protocol on a
    dup'd copy of the real stdout, while redirecting fd 1/2 into the
    capture pipeline for the run's lifetime. Never mutates the target
    project."""

    _ndjson_emitter = None
    _ndjson_stdout_capture = None
    _ndjson_stderr_capture = None

    def get_resultclass(self):
        # NOT `self.resultclass` -- DiscoverRunner.run_suite() builds its
        # TextTestRunner kwargs from get_resultclass(), not from a
        # `resultclass` instance attribute (confirmed against a real
        # Django installation: the base implementation only branches on
        # `debug_sql`/`pdb` and otherwise returns None, silently ignoring
        # any `self.resultclass` assignment). While run_tests() has set up
        # its NDJSON wiring, return a factory that unittest.TextTestRunner
        # can call with its usual (stream, descriptions, verbosity[,
        # durations=...]) arguments -- all ignored, since NDJSONResult
        # sources everything from the emitter/capture pipeline instead.
        if self._ndjson_emitter is None:
            return super().get_resultclass()

        emitter = self._ndjson_emitter
        stdout_capture = self._ndjson_stdout_capture
        stderr_capture = self._ndjson_stderr_capture

        def make_result(*args, **kwargs):
            return NDJSONResult(
                emitter,
                stdout_capture=stdout_capture,
                stderr_capture=stderr_capture,
            )

        return make_result

    def run_tests(self, test_labels, extra_tests=None, **kwargs):
        # Reserve a private descriptor for protocol writes before anything
        # else touches stdout, and emit run_start as the very first action
        # -- before build_suite()/setup_databases() -- per design, so the
        # Go-side startup-timeout window covers only interpreter/Django
        # import and shim startup, never migrations.
        ndjson_fd = os.dup(1)
        ndjson_stream = os.fdopen(ndjson_fd, "w", buffering=1, closefd=True)
        emitter = EventEmitter(ndjson_stream)

        stdout_capture = OutputCapture(emitter, event_type="stdout", target_fd=1)
        stderr_capture = OutputCapture(emitter, event_type="stderr", target_fd=2)
        stdout_capture.start()
        stderr_capture.start()

        emitter.emit("run_start")

        try:
            # DiscoverRunner.build_suite() dropped the positional
            # extra_tests parameter in modern Django (confirmed against a
            # real installation via the internal/runner end-to-end test --
            # passing it positionally raises TypeError there). extra_tests
            # is essentially unused by the normal `manage.py test`
            # invocation path this shim targets; when a caller does supply
            # it, append the tests after the fact instead, which works
            # identically across Django versions.
            suite = self.build_suite(test_labels)
            if extra_tests:
                for test in extra_tests:
                    suite.addTest(test)
            # suite_built is emitted immediately after build_suite()
            # completes and before setup_databases(), giving the UI an
            # authoritative total once the suite is actually built.
            emitter.emit("suite_built", total=suite.countTestCases())

            if hasattr(self, "get_databases"):
                databases = self.get_databases(suite)
                # Mirror DiscoverRunner.run_tests: a ParallelTestSuite reads
                # suite.serialized_aliases/used_aliases in initialize_suite()
                # (and setup_databases consumes serialized_aliases too).
                # Because we override run_tests wholesale, we must reproduce
                # these assignments or `--parallel N` crashes with
                # "AttributeError: 'ParallelTestSuite' object has no attribute
                # 'serialized_aliases'" before a single test runs. The
                # sequential (parallel<=1) path builds a plain suite that
                # never reads them, so this is harmless there.
                try:
                    serialized_aliases = {
                        alias for alias, serialize in databases.items() if serialize
                    }
                except AttributeError:  # pragma: no cover - non-dict databases (older API)
                    serialized_aliases = set()
                try:
                    suite.serialized_aliases = serialized_aliases
                    suite.used_aliases = set(databases)
                except AttributeError:  # pragma: no cover - suite forbids attrs
                    pass
                old_config = self.setup_databases(
                    aliases=databases, serialized_aliases=serialized_aliases
                )
            else:  # pragma: no cover - older Django API fallback
                old_config = self.setup_databases()

            # The resultclass hook only tracks the current test id for
            # capture tagging and contributes outcome/traceback data; the
            # OS-level capture pipeline is the single mechanism owning
            # stdout/stderr buffering (see capture.py / result.py). Wired
            # via get_resultclass() above -- see its docstring for why a
            # plain `self.resultclass = ...` assignment does not work on
            # modern Django.
            self._ndjson_emitter = emitter
            self._ndjson_stdout_capture = stdout_capture
            self._ndjson_stderr_capture = stderr_capture

            result = self.run_suite(suite)
            self.teardown_databases(old_config)

            emitter.emit(
                "run_end",
                passed=self._passed_count(result),
                failed=len(getattr(result, "failures", [])),
                errored=len(getattr(result, "errors", [])),
                skipped=len(getattr(result, "skipped", [])),
                expected_failures=len(getattr(result, "expectedFailures", [])),
                unexpected_successes=len(getattr(result, "unexpectedSuccesses", [])),
            )

            return self.suite_result(suite, result)
        finally:
            self._ndjson_emitter = None
            self._ndjson_stdout_capture = None
            self._ndjson_stderr_capture = None
            stdout_capture.stop()
            stderr_capture.stop()
            ndjson_stream.close()

    @staticmethod
    def _passed_count(result):
        failing = (
            len(getattr(result, "failures", []))
            + len(getattr(result, "errors", []))
            + len(getattr(result, "skipped", []))
            + len(getattr(result, "expectedFailures", []))
            + len(getattr(result, "unexpectedSuccesses", []))
        )
        return max(0, getattr(result, "testsRun", 0) - failing)
