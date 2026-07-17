"""Tests for runnershim.capture: the OS-level stdout/stderr capture
pipeline (dup'd fd, background drain thread, mutex-protected current test
id, boundary flush/quiesce before id mutation).

These tests use os.pipe() as a stand-in "target fd" -- never the real
process stdout/stderr fd 1/2 -- so they exercise the exact same fd-level
dup2/pipe/thread mechanics the production shim uses against a real fd,
without ever touching this test process's own console output.
"""
import os
import threading
import time
import unittest

from runnershim.capture import OutputCapture


class _FakeEmitter:
    """Records (event_type, id, data) tuples instead of writing NDJSON."""

    def __init__(self):
        self.events = []
        self._lock = threading.Lock()

    def emit(self, event_type, **fields):
        with self._lock:
            self.events.append((event_type, fields.get("id"), fields.get("data")))


class OutputCaptureTests(unittest.TestCase):
    def _make_target_fd(self):
        """Create a pipe and return (read_fd, write_fd). The write_fd is
        used as the "target_fd" OutputCapture redirects -- standing in for
        a real fd 1/2 without touching this process's actual stdio."""
        r, w = os.pipe()
        self.addCleanup(self._safe_close, r)
        return r, w

    @staticmethod
    def _safe_close(fd):
        try:
            os.close(fd)
        except OSError:
            pass

    def test_bytes_written_to_target_fd_are_emitted_tagged_with_current_id(self):
        _unused_r, target_fd = self._make_target_fd()
        emitter = _FakeEmitter()
        capture = OutputCapture(emitter, event_type="stdout", target_fd=target_fd)
        capture.start()
        try:
            capture.set_current_id("app.tests.T.test_one")
            os.write(target_fd, b"hello from test\n")
            capture.quiesce()
        finally:
            capture.stop()

        data = b"".join(
            d.encode() if isinstance(d, str) else d
            for (_etype, tid, d) in emitter.events
            if tid == "app.tests.T.test_one"
        )
        self.assertIn(b"hello from test\n", data)

    def test_set_current_id_flushes_and_quiesces_before_mutating_id(self):
        """[JD-2] Regression: bytes written under test N's id must never be
        attributed to test N+1, even though the drain thread races with the
        main thread's id mutation. set_current_id must fully quiesce the
        drain thread (consuming everything written so far) before the id
        changes."""
        _unused_r, target_fd = self._make_target_fd()
        emitter = _FakeEmitter()
        capture = OutputCapture(emitter, event_type="stdout", target_fd=target_fd)
        capture.start()
        try:
            capture.set_current_id("test_one")
            os.write(target_fd, b"output-from-test-one")

            # This is the exact race the design's boundary-flush section
            # protects against: advancing to the next id must not let
            # "output-from-test-one" leak into test_two's bucket.
            capture.set_current_id("test_two")
            os.write(target_fd, b"output-from-test-two")
            capture.quiesce()
        finally:
            capture.stop()

        by_id = {}
        for _etype, tid, data in emitter.events:
            by_id.setdefault(tid, []).append(data)

        test_one_data = "".join(by_id.get("test_one", []))
        test_two_data = "".join(by_id.get("test_two", []))

        self.assertIn("output-from-test-one", test_one_data)
        self.assertNotIn("output-from-test-one", test_two_data)
        self.assertIn("output-from-test-two", test_two_data)
        self.assertNotIn("output-from-test-two", test_one_data)

    def test_quiesce_blocks_until_all_prior_writes_are_drained(self):
        _unused_r, target_fd = self._make_target_fd()
        emitter = _FakeEmitter()
        capture = OutputCapture(emitter, event_type="stdout", target_fd=target_fd)
        capture.start()
        try:
            capture.set_current_id("t")
            for _ in range(200):
                os.write(target_fd, b"x")
            capture.quiesce()
            # Immediately after quiesce() returns, every byte written above
            # must already have been emitted -- no race window.
            total = sum(len(d) for (_e, tid, d) in emitter.events if tid == "t")
        finally:
            capture.stop()

        self.assertEqual(total, 200)

    def test_restores_the_original_fd_on_stop(self):
        r, target_fd = self._make_target_fd()
        saved_dup = os.dup(target_fd)
        self.addCleanup(self._safe_close, saved_dup)

        emitter = _FakeEmitter()
        capture = OutputCapture(emitter, event_type="stdout", target_fd=target_fd)
        capture.start()
        capture.stop()

        # After stop(), target_fd must behave like the original write end
        # again -- writing to it must NOT reach our capture (capture has
        # torn down its drain thread and pipe).
        before = len(emitter.events)
        os.write(target_fd, b"post-stop write\n")
        time.sleep(0.05)
        self.assertEqual(len(emitter.events), before)


if __name__ == "__main__":
    unittest.main()
