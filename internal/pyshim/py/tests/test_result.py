"""Tests for runnershim.result: the custom TestResult that emits the full
NDJSON event protocol while driving a synthetic (plain unittest) test
suite -- no Django project required.

Covers task 1a.1 (envelope + full event set from a real run) and task
1a.4 / [JD-2] (startTest/stopTest flush stdout/stderr and quiesce the
capture pipeline before mutating the current-test id, so output is never
misattributed across tests).
"""
import io
import json
import unittest

from runnershim.protocol import EventEmitter
from runnershim.result import NDJSONResult, highest_precedence_outcome

# Imported as a module (not `from .fixtures import SomeCase`) so unittest's
# discovery -- which collects ANY unittest.TestCase subclass reachable as a
# top-level name in this module's namespace, imports included -- never
# re-collects these synthetic fixtures as real, independently-run tests.
# They are only ever driven indirectly, wrapped in a suite handed to
# NDJSONResult below.
from . import fixtures as _fixtures


def _run_suite(suite, emitter):
    result = NDJSONResult(emitter)
    result.startTestRun()
    suite.run(result)
    result.stopTestRun()
    return result


def _parse_lines(stream):
    return [json.loads(l) for l in stream.getvalue().splitlines() if l.strip()]


class NDJSONResultEventProtocolTests(unittest.TestCase):
    def test_full_event_set_for_a_mixed_run(self):
        stream = io.StringIO()
        emitter = EventEmitter(stream, run_id="run-xyz")
        suite = unittest.TestSuite()
        suite.addTest(_fixtures.PassingCase("test_ok"))
        suite.addTest(_fixtures.FailingCase("test_fail"))

        _run_suite(suite, emitter)

        events = _parse_lines(stream)
        event_types = [e["event"] for e in events]

        self.assertIn("test_start", event_types)
        self.assertIn("test_end", event_types)

        for e in events:
            self.assertEqual(e["v"], 1)
            self.assertEqual(e["run_id"], "run-xyz")
            self.assertIn("ts", e)

        outcomes = {e["id"]: e["outcome"] for e in events if e["event"] == "test_end"}
        pass_id = [k for k in outcomes if k.endswith("test_ok")][0]
        fail_id = [k for k in outcomes if k.endswith("test_fail")][0]
        self.assertEqual(outcomes[pass_id], "pass")
        self.assertEqual(outcomes[fail_id], "fail")

    def test_error_outcome_and_traceback_captured(self):
        stream = io.StringIO()
        emitter = EventEmitter(stream, run_id="r")
        suite = unittest.TestSuite()
        suite.addTest(_fixtures.ErroringCase("test_error"))

        _run_suite(suite, emitter)

        test_ends = [e for e in _parse_lines(stream) if e["event"] == "test_end"]
        self.assertEqual(len(test_ends), 1)
        self.assertEqual(test_ends[0]["outcome"], "error")
        self.assertIn("RuntimeError", test_ends[0]["traceback"])

    def test_skip_expected_failure_and_unexpected_success_outcomes(self):
        stream = io.StringIO()
        emitter = EventEmitter(stream, run_id="r")
        suite = unittest.TestSuite()
        suite.addTest(_fixtures.SkippedCase("test_skip"))
        suite.addTest(_fixtures.ExpectedFailureCase("test_expected_failure"))
        suite.addTest(_fixtures.UnexpectedSuccessCase("test_unexpected_success"))

        _run_suite(suite, emitter)

        test_ends = {
            e["id"].rsplit(".", 1)[-1]: e["outcome"]
            for e in _parse_lines(stream)
            if e["event"] == "test_end"
        }
        self.assertEqual(test_ends["test_skip"], "skip")
        self.assertEqual(test_ends["test_expected_failure"], "expected_failure")
        self.assertEqual(test_ends["test_unexpected_success"], "unexpected_success")

    def test_duration_ms_is_a_non_negative_integer(self):
        stream = io.StringIO()
        emitter = EventEmitter(stream, run_id="r")
        suite = unittest.TestSuite()
        suite.addTest(_fixtures.PassingCase("test_ok"))

        _run_suite(suite, emitter)

        test_end = [e for e in _parse_lines(stream) if e["event"] == "test_end"][0]
        self.assertIsInstance(test_end["duration_ms"], int)
        self.assertGreaterEqual(test_end["duration_ms"], 0)

    def test_subtests_emit_subtest_end_and_aggregate_by_precedence(self):
        stream = io.StringIO()
        emitter = EventEmitter(stream, run_id="r")
        suite = unittest.TestSuite()
        suite.addTest(_fixtures.SubTestCase("test_with_subtests"))

        _run_suite(suite, emitter)

        events = _parse_lines(stream)
        subtest_ends = [e for e in events if e["event"] == "subtest_end"]
        test_ends = [e for e in events if e["event"] == "test_end"]

        self.assertEqual(len(subtest_ends), 3)
        self.assertEqual(len(test_ends), 1)
        # value=2 fails -> highest-precedence outcome among {pass,fail,pass}
        # is "fail", so the parent test_end must report "fail".
        self.assertEqual(test_ends[0]["outcome"], "fail")
        subtest_outcomes = {s["subtest_id"]: s["outcome"] for s in subtest_ends}
        fail_keys = [k for k, v in subtest_outcomes.items() if v == "fail"]
        self.assertEqual(len(fail_keys), 1)


class HighestPrecedenceOutcomeTests(unittest.TestCase):
    def test_precedence_order_error_beats_everything(self):
        outcomes = ["pass", "skip", "error", "fail"]
        self.assertEqual(highest_precedence_outcome(outcomes), "error")

    def test_precedence_order_fail_beats_unexpected_success_skip_expected_pass(self):
        outcomes = ["pass", "unexpected_success", "skip", "expected_failure", "fail"]
        self.assertEqual(highest_precedence_outcome(outcomes), "fail")

    def test_precedence_order_unexpected_success_beats_skip_expected_pass(self):
        outcomes = ["pass", "skip", "expected_failure", "unexpected_success"]
        self.assertEqual(highest_precedence_outcome(outcomes), "unexpected_success")

    def test_all_pass_yields_pass(self):
        self.assertEqual(highest_precedence_outcome(["pass", "pass"]), "pass")


class _FakeCapture:
    """Records the sequence of (flush_call_count_at_set_id_time,
    id_value) so the test can assert flush-before-quiesce-before-mutate
    ordering without real OS fds."""

    def __init__(self, calls):
        self._calls = calls

    def set_current_id(self, new_id):
        self._calls.append(("set_current_id", new_id))


class _FakeStream:
    def __init__(self, calls, name):
        self._calls = calls
        self._name = name

    def flush(self):
        self._calls.append(("flush", self._name))


class BoundaryFlushOrderingTests(unittest.TestCase):
    """[JD-2] startTest/stopTest must flush sys.stdout/sys.stderr as their
    FIRST action, before the capture pipeline's id is mutated -- otherwise
    Python-level buffered output for the outgoing test can still be sitting
    unflushed when the id changes, and would surface mis-tagged once it
    eventually reaches the OS pipe."""

    def test_start_test_flushes_streams_before_advancing_capture_id(self):
        calls = []
        stdout_capture = _FakeCapture(calls)
        stderr_capture = _FakeCapture(calls)
        stream = io.StringIO()
        emitter = EventEmitter(stream, run_id="r")

        result = NDJSONResult(
            emitter,
            stdout_capture=stdout_capture,
            stderr_capture=stderr_capture,
            stdout_stream=_FakeStream(calls, "stdout"),
            stderr_stream=_FakeStream(calls, "stderr"),
        )

        case = _fixtures.PassingCase("test_ok")
        result.startTest(case)

        names = [c[0] for c in calls]
        flush_indices = [i for i, n in enumerate(names) if n == "flush"]
        set_id_indices = [i for i, n in enumerate(names) if n == "set_current_id"]

        self.assertTrue(flush_indices, "flush() was never called")
        self.assertTrue(set_id_indices, "set_current_id() was never called")
        self.assertLess(
            max(flush_indices),
            min(set_id_indices),
            "sys.stdout/sys.stderr must be flushed before the capture id advances",
        )
        # And flush must be the very first thing that happens in startTest.
        self.assertEqual(names[0], "flush")

    def test_stop_test_flushes_streams_before_clearing_capture_id(self):
        calls = []
        stdout_capture = _FakeCapture(calls)
        stderr_capture = _FakeCapture(calls)

        stream = io.StringIO()
        emitter = EventEmitter(stream, run_id="r")
        result = NDJSONResult(
            emitter,
            stdout_capture=stdout_capture,
            stderr_capture=stderr_capture,
            stdout_stream=_FakeStream(calls, "stdout"),
            stderr_stream=_FakeStream(calls, "stderr"),
        )
        case = _fixtures.PassingCase("test_ok")
        result.startTest(case)
        calls.clear()

        result.addSuccess(case)
        result.stopTest(case)

        names = [c[0] for c in calls]
        self.assertEqual(names[0], "flush", "stopTest must flush before anything else")
        flush_indices = [i for i, n in enumerate(names) if n == "flush"]
        set_id_indices = [i for i, n in enumerate(names) if n == "set_current_id"]
        self.assertLess(max(flush_indices), min(set_id_indices))


if __name__ == "__main__":
    unittest.main()
