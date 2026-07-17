"""Tests for runnershim.protocol: the versioned NDJSON envelope writer.

Run with: python -m unittest discover -s py/tests -t py -v
(from internal/pyshim/), or via the project's interpreter-resolution order.
"""
import io
import json
import unittest

from runnershim.protocol import CHUNK_SIZE, EventEmitter, emit_chunked


class EventEmitterTests(unittest.TestCase):
    def test_emit_writes_one_json_object_per_line(self):
        stream = io.StringIO()
        emitter = EventEmitter(stream, run_id="run-1")

        emitter.emit("run_start")

        lines = stream.getvalue().splitlines()
        self.assertEqual(len(lines), 1)
        envelope = json.loads(lines[0])
        self.assertEqual(envelope["event"], "run_start")

    def test_envelope_has_version_event_ts_and_run_id(self):
        stream = io.StringIO()
        emitter = EventEmitter(stream, run_id="fixed-run-id")

        emitter.emit("suite_built", total=7)

        envelope = json.loads(stream.getvalue().splitlines()[0])
        self.assertEqual(envelope["v"], 1)
        self.assertEqual(envelope["event"], "suite_built")
        self.assertEqual(envelope["run_id"], "fixed-run-id")
        self.assertIsInstance(envelope["ts"], int)
        self.assertEqual(envelope["total"], 7)

    def test_generates_a_run_id_when_none_given(self):
        stream = io.StringIO()
        emitter = EventEmitter(stream)

        emitter.emit("run_start")

        envelope = json.loads(stream.getvalue().splitlines()[0])
        self.assertTrue(envelope["run_id"])

    def test_multiple_emits_share_the_same_run_id(self):
        stream = io.StringIO()
        emitter = EventEmitter(stream)

        emitter.emit("run_start")
        emitter.emit("test_start", id="app.tests.T.test_x")

        lines = [json.loads(l) for l in stream.getvalue().splitlines()]
        self.assertEqual(lines[0]["run_id"], lines[1]["run_id"])

    def test_extra_fields_are_merged_into_the_envelope(self):
        stream = io.StringIO()
        emitter = EventEmitter(stream, run_id="r")

        emitter.emit(
            "test_end",
            id="app.tests.T.test_x",
            outcome="fail",
            duration_ms=12,
            traceback="Traceback...",
        )

        envelope = json.loads(stream.getvalue().splitlines()[0])
        self.assertEqual(envelope["id"], "app.tests.T.test_x")
        self.assertEqual(envelope["outcome"], "fail")
        self.assertEqual(envelope["duration_ms"], 12)
        self.assertEqual(envelope["traceback"], "Traceback...")

    def test_emit_flushes_the_stream(self):
        flushed = []

        class TrackingStream(io.StringIO):
            def flush(self):
                flushed.append(True)
                return super().flush()

        emitter = EventEmitter(TrackingStream(), run_id="r")
        emitter.emit("run_start")

        self.assertTrue(flushed, "emit() must flush so events are not buffered")


class EmitChunkedTests(unittest.TestCase):
    def test_data_under_the_cap_produces_a_single_event(self):
        stream = io.StringIO()
        emitter = EventEmitter(stream, run_id="r")

        emit_chunked(emitter, "stdout", "app.tests.T.test_x", "hello\n")

        lines = [json.loads(l) for l in stream.getvalue().splitlines()]
        self.assertEqual(len(lines), 1)
        self.assertEqual(lines[0]["event"], "stdout")
        self.assertEqual(lines[0]["id"], "app.tests.T.test_x")
        self.assertEqual(lines[0]["data"], "hello\n")

    def test_data_over_the_cap_is_split_into_sequential_events(self):
        stream = io.StringIO()
        emitter = EventEmitter(stream, run_id="r")
        data = ("a" * CHUNK_SIZE) + ("b" * CHUNK_SIZE) + "tail"

        emit_chunked(emitter, "stdout", "app.tests.T.test_big", data)

        lines = [json.loads(l) for l in stream.getvalue().splitlines()]
        self.assertEqual(len(lines), 3)
        for line in lines:
            self.assertLessEqual(len(line["data"]), CHUNK_SIZE)
            self.assertEqual(line["id"], "app.tests.T.test_big")
        reassembled = "".join(line["data"] for line in lines)
        self.assertEqual(reassembled, data)

    def test_empty_data_emits_nothing(self):
        stream = io.StringIO()
        emitter = EventEmitter(stream, run_id="r")

        emit_chunked(emitter, "stdout", "app.tests.T.test_x", "")

        self.assertEqual(stream.getvalue(), "")


if __name__ == "__main__":
    unittest.main()
