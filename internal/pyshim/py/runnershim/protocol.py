"""Versioned NDJSON envelope protocol.

One JSON object per line: ``{"v": 1, "event": <type>, "ts": <unixms>,
"run_id": <uuid>}`` plus event-specific fields. See the design doc's "NDJSON
event schema" section for the full event catalogue. This module has zero
Django dependency -- it is pure stdlib and fully unit-testable.
"""
import json
import time
import uuid

#: Schema version written into every envelope's "v" field.
SCHEMA_VERSION = 1

#: Maximum "data" payload size (bytes, measured in characters here since the
#: shim works with str) for a single stdout/stderr event. Content beyond
#: this cap is split across multiple sequential events sharing the same id,
#: consumed in stream order.
CHUNK_SIZE = 32 * 1024


class EventEmitter:
    """Writes versioned NDJSON envelope events to a text stream.

    The stream is expected to be the dup'd real stdout reserved exclusively
    for protocol writes (see the design's "NDJSON transport channel"
    section) -- never the redirected sys.stdout used for test output
    capture.
    """

    def __init__(self, stream, run_id=None):
        self._stream = stream
        self.run_id = run_id or str(uuid.uuid4())

    def emit(self, event_type, **fields):
        """Write one NDJSON line for ``event_type`` with the given fields
        merged into the envelope."""
        envelope = {
            "v": SCHEMA_VERSION,
            "event": event_type,
            "ts": int(time.time() * 1000),
            "run_id": self.run_id,
        }
        envelope.update(fields)
        self._stream.write(json.dumps(envelope, separators=(",", ":")))
        self._stream.write("\n")
        # Flush immediately: this stream is a live protocol channel a Go
        # reader is scanning line-by-line; buffering here would delay
        # otherwise-live events.
        self._stream.flush()


def emit_chunked(emitter, event_type, test_id, data):
    """Emit ``data`` as one or more ``event_type`` events tagged with
    ``test_id``, splitting at CHUNK_SIZE and preserving stream order so the
    Go-side OutputCollector can reassemble them losslessly. Emits nothing
    for empty data.
    """
    if not data:
        return
    for start in range(0, len(data), CHUNK_SIZE):
        emitter.emit(event_type, id=test_id, data=data[start : start + CHUNK_SIZE])
