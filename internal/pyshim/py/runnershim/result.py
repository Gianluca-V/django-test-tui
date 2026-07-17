"""Custom unittest.TestResult emitting the full NDJSON event protocol.

Zero Django dependency: this drives any plain unittest.TestSuite (Django's
DiscoverRunner ultimately builds and runs a unittest-compatible suite too,
via ``runner.py``), so it is fully unit-testable against synthetic test
cases -- no Django project required.

Per design ("Capture layering"), this class does NOT buffer stdout/stderr
itself -- the OutputCapture pipeline (capture.py) is the single mechanism
that owns that job. startTest/stopTest only track the current test id (via
the supplied capture objects, which own the id-advance + quiesce dance) and
contribute outcome/traceback data to test_end/subtest_end.
"""
import sys
import time
import traceback
import unittest

#: Outcome aggregation precedence, lowest to highest, per design:
#: "error > fail > unexpected_success > skip > expected_failure > pass".
_OUTCOME_PRECEDENCE = [
    "pass",
    "expected_failure",
    "skip",
    "unexpected_success",
    "fail",
    "error",
]
_PRECEDENCE_INDEX = {name: i for i, name in enumerate(_OUTCOME_PRECEDENCE)}


def highest_precedence_outcome(outcomes):
    """Return the single outcome with the highest aggregation precedence
    among ``outcomes`` (a non-empty iterable of outcome strings)."""
    return max(outcomes, key=lambda o: _PRECEDENCE_INDEX[o])


class _NullCapture:
    """No-op stand-in used when no OutputCapture is wired (e.g. protocol
    tests that don't care about stdout/stderr capture at all)."""

    def set_current_id(self, new_id):
        pass


_NULL_CAPTURE = _NullCapture()


def _test_id(test):
    return test.id()


def _format_exc_info(exc_info):
    return "".join(traceback.format_exception(*exc_info))


class NDJSONResult(unittest.TestResult):
    """TestResult that emits ``test_start``/``test_end``/``subtest_end``
    NDJSON events via ``emitter`` while a suite runs.

    ``stdout_capture``/``stderr_capture`` are objects exposing
    ``set_current_id(id)`` (real usage: ``capture.OutputCapture`` instances
    wired to fd 1 / fd 2 by ``runner.py``; defaults to a no-op). Every call
    to set_current_id is preceded by a flush of ``stdout_stream`` /
    ``stderr_stream`` (defaults to ``sys.stdout`` / ``sys.stderr``), and
    that flush is always the *first* action of startTest/stopTest -- before
    the id advances -- so Python-level buffered output for the outgoing
    test cannot bleed into the next test's tag. [JD-2]
    """

    def __init__(
        self,
        emitter,
        stdout_capture=None,
        stderr_capture=None,
        stdout_stream=None,
        stderr_stream=None,
    ):
        super().__init__()
        self._emitter = emitter
        self._stdout_capture = stdout_capture or _NULL_CAPTURE
        self._stderr_capture = stderr_capture or _NULL_CAPTURE
        self._stdout_stream = stdout_stream
        self._stderr_stream = stderr_stream

        self._start_times = {}
        self._outcomes = {}
        self._tracebacks = {}
        self._subtest_outcomes = {}

    # -- boundary flush / capture-id advance -------------------------------

    def _flush_streams(self):
        (self._stdout_stream or sys.stdout).flush()
        (self._stderr_stream or sys.stderr).flush()

    def _advance_capture_id(self, new_id):
        self._stdout_capture.set_current_id(new_id)
        self._stderr_capture.set_current_id(new_id)

    # -- unittest.TestResult hooks ------------------------------------------

    def startTest(self, test):
        # [JD-2] First step, before anything else: flush, then advance
        # (which itself quiesces the drain thread before mutating the id).
        self._flush_streams()
        test_id = _test_id(test)
        self._advance_capture_id(test_id)

        super().startTest(test)
        self._start_times[test_id] = time.monotonic()
        self._subtest_outcomes[test_id] = []
        self._emitter.emit("test_start", id=test_id)

    def stopTest(self, test):
        # [JD-2] Same ordering as startTest: flush before the id is
        # cleared, so trailing output for this test isn't lost/mistagged.
        self._flush_streams()
        self._advance_capture_id(None)

        super().stopTest(test)
        test_id = _test_id(test)
        start = self._start_times.pop(test_id, None)
        duration_ms = int((time.monotonic() - start) * 1000) if start is not None else 0

        subtests = self._subtest_outcomes.pop(test_id, [])
        own_outcome = self._outcomes.pop(test_id, None)
        candidates = list(subtests)
        if own_outcome is not None:
            candidates.append(own_outcome)
        outcome = highest_precedence_outcome(candidates) if candidates else "pass"

        fields = {"id": test_id, "outcome": outcome, "duration_ms": duration_ms}
        traceback_text = self._tracebacks.pop(test_id, None)
        if traceback_text:
            fields["traceback"] = traceback_text
        self._emitter.emit("test_end", **fields)

    def addSuccess(self, test):
        super().addSuccess(test)
        self._outcomes[_test_id(test)] = "pass"

    def addFailure(self, test, err):
        super().addFailure(test, err)
        self._outcomes[_test_id(test)] = "fail"
        self._tracebacks[_test_id(test)] = _format_exc_info(err)

    def addError(self, test, err):
        super().addError(test, err)
        self._outcomes[_test_id(test)] = "error"
        self._tracebacks[_test_id(test)] = _format_exc_info(err)

    def addSkip(self, test, reason):
        super().addSkip(test, reason)
        self._outcomes[_test_id(test)] = "skip"

    def addExpectedFailure(self, test, err):
        super().addExpectedFailure(test, err)
        self._outcomes[_test_id(test)] = "expected_failure"
        self._tracebacks[_test_id(test)] = _format_exc_info(err)

    def addUnexpectedSuccess(self, test):
        super().addUnexpectedSuccess(test)
        self._outcomes[_test_id(test)] = "unexpected_success"

    def addSubTest(self, test, subtest, err):
        super().addSubTest(test, subtest, err)
        test_id = _test_id(test)

        if err is None:
            outcome = "pass"
            traceback_text = None
        elif issubclass(err[0], test.failureException):
            outcome = "fail"
            traceback_text = _format_exc_info(err)
        else:
            outcome = "error"
            traceback_text = _format_exc_info(err)

        self._subtest_outcomes.setdefault(test_id, []).append(outcome)

        fields = {
            "parent_id": test_id,
            "subtest_id": subtest.id(),
            "outcome": outcome,
        }
        if traceback_text:
            fields["traceback"] = traceback_text
        self._emitter.emit("subtest_end", **fields)
