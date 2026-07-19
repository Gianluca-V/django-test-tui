"""OS-level stdout/stderr capture pipeline.

See the design's "NDJSON transport channel" section. The real protocol
data travels on a dup'd copy of the real stdout fd, reserved exclusively
for NDJSON writes; anything a test writes to fd 1/2 (print(), warnings,
C-extension output) is redirected into this capture pipeline instead and
re-emitted as chunked ``stdout``/``stderr`` NDJSON events tagged with the
current test id.

A single background thread drains the redirected fd continuously for the
entire run lifetime, converting bytes into events as they arrive. The
current-test-id is mutex-protected; at each id boundary the caller (the
custom TestResult's startTest/stopTest hooks) must first flush
sys.stdout/sys.stderr and then call ``quiesce()`` -- which blocks until
every byte written before the call has been drained and emitted under the
*outgoing* id -- before mutating the id. This ordering (flush -> quiesce ->
mutate id) is what prevents output from bleeding across tests.

This module has zero Django dependency -- it targets an OS-level fd number
supplied by the caller (production wires this to fd 1 / fd 2; tests wire it
to a private pipe so real console output is never touched).
"""
import collections
import os
import threading

from .protocol import emit_chunked

#: Bytes read per os.read() call from the capture pipe.
_READ_CHUNK_SIZE = 65536

#: Bytes used for the quiesce() barrier marker. Large and random enough
#: that a test writing arbitrary binary/text output will not collide with
#: it in practice.
_MARKER_SIZE = 16

#: Default timeout (seconds) for quiesce()/stop() to observe their marker.
_DEFAULT_TIMEOUT = 5.0


class _Drain:
    """Background thread that reads a pipe fd and turns bytes into chunked
    NDJSON events tagged with whatever id is "current" at the moment each
    chunk is processed, with support for a marker-based drain barrier used
    by OutputCapture.quiesce()."""

    def __init__(self, read_fd, emit_chunk, get_current_id):
        self._read_fd = read_fd
        self._emit_chunk = emit_chunk
        self._get_current_id = get_current_id
        self._buffer = b""
        self._markers = collections.deque()
        self._markers_lock = threading.Lock()
        self._thread = threading.Thread(target=self._run, daemon=True)

    def start(self):
        self._thread.start()

    def join(self, timeout=None):
        self._thread.join(timeout=timeout)

    def is_alive(self):
        return self._thread.is_alive()

    def add_marker(self, marker):
        event = threading.Event()
        with self._markers_lock:
            self._markers.append((marker, event))
        return event

    def _run(self):
        while True:
            try:
                chunk = os.read(self._read_fd, _READ_CHUNK_SIZE)
            except OSError:
                break
            if not chunk:
                break  # EOF: every write end has been closed.
            self._buffer += chunk
            self._process_buffer()
        if self._buffer:
            self._emit_chunk(self._get_current_id(), self._decode(self._buffer))
            self._buffer = b""

    def _process_buffer(self):
        while True:
            with self._markers_lock:
                pending = self._markers[0] if self._markers else None

            if pending is None:
                if self._buffer:
                    self._emit_chunk(self._get_current_id(), self._decode(self._buffer))
                    self._buffer = b""
                return

            marker, event = pending
            idx = self._buffer.find(marker)
            if idx == -1:
                # The marker might straddle this read and the next one;
                # only flush the portion that is guaranteed marker-free.
                safe_len = max(0, len(self._buffer) - (len(marker) - 1))
                if safe_len:
                    self._emit_chunk(self._get_current_id(), self._decode(self._buffer[:safe_len]))
                    self._buffer = self._buffer[safe_len:]
                return

            pre = self._buffer[:idx]
            if pre:
                self._emit_chunk(self._get_current_id(), self._decode(pre))
            self._buffer = self._buffer[idx + len(marker) :]
            with self._markers_lock:
                self._markers.popleft()
            event.set()
            # Loop again: buffer may still hold more content or markers.

    @staticmethod
    def _decode(data):
        return data.decode("utf-8", errors="replace")


class OutputCapture:
    """Redirects ``target_fd`` into a background-drained capture pipe and
    re-emits everything written to it as chunked NDJSON events of
    ``event_type`` ("stdout" or "stderr"), tagged with the current test id.
    """

    def __init__(self, emitter, event_type, target_fd):
        self._emitter = emitter
        self._event_type = event_type
        self._target_fd = target_fd

        self._id_lock = threading.Lock()
        self._current_id = None

        self._saved_fd = None
        self._pipe_r = None
        self._pipe_w = None
        self._drain = None

    def start(self):
        """Begin capturing: dup the target fd aside (so it can be restored
        by stop()), create a pipe, and redirect target_fd to the pipe's
        write end. Starts the background drain thread."""
        self._saved_fd = os.dup(self._target_fd)
        self._pipe_r, self._pipe_w = os.pipe()
        os.dup2(self._pipe_w, self._target_fd)

        self._drain = _Drain(self._pipe_r, self._emit_chunk, self._get_current_id)
        self._drain.start()

    def _emit_chunk(self, test_id, data):
        emit_chunked(self._emitter, self._event_type, test_id, data)

    def _get_current_id(self):
        with self._id_lock:
            return self._current_id

    def set_current_id(self, new_id):
        """Advance the current test id. Per design, this MUST be called
        only after the caller has already flushed sys.stdout/sys.stderr
        for the outgoing test (the boundary-flush is the caller's
        responsibility, since this class only owns fd-level capture, not
        the Python-level buffered streams). This method itself performs
        the quiesce step -- draining every byte written under the outgoing
        id -- before mutating the id, so output can never be misattributed
        to the wrong test. [JD-2]"""
        self.quiesce()
        with self._id_lock:
            self._current_id = new_id

    def quiesce(self, timeout=_DEFAULT_TIMEOUT):
        """Block until every byte written to target_fd before this call has
        been read and emitted by the drain thread. Implemented via a
        random marker written after everything else: once the drain thread
        observes the marker in-order, it is guaranteed to have already
        processed (and emitted) every byte written before it."""
        marker = os.urandom(_MARKER_SIZE)
        event = self._drain.add_marker(marker)
        os.write(self._target_fd, marker)
        event.wait(timeout)

    def stop(self):
        """Quiesce, restore the original fd, and tear down the drain
        thread. Safe to call once after start().

        Bounded by design: every step above this comment either completes
        immediately or is itself timeout-bounded (quiesce()'s
        event.wait(timeout), join(timeout=...)), so stop() as a whole
        never blocks past roughly _DEFAULT_TIMEOUT. The final
        os.close(self._pipe_r) is the one exception if not guarded: on at
        least one platform, closing a pipe read-end fd from this thread
        while the drain thread is STILL genuinely blocked inside its own
        os.read() on that same fd (i.e. join() above timed out without the
        thread actually exiting) can itself block indefinitely, waiting on
        an internal per-fd lock the blocked read() call is holding --
        silently turning a bounded stop() into an unbounded hang. Only
        close pipe_r once the drain thread has actually exited; if it
        hasn't, leave the fd for the OS to reclaim at process exit instead
        of risking that hang.
        """
        self.quiesce()
        os.dup2(self._saved_fd, self._target_fd)
        os.close(self._pipe_w)
        os.close(self._saved_fd)
        self._drain.join(timeout=_DEFAULT_TIMEOUT)
        if not self._drain.is_alive():
            os.close(self._pipe_r)
