package runner

import "sync"

// stderrRingCapacity bounds the raw-stderr ring buffer used only for the
// failure-signature heuristic (see design: "Signature-heuristic data
// source"). It never carries protocol data -- the NDJSON stream travels
// exclusively over stdout.
const stderrRingCapacity = 4 * 1024

// ringBuffer is a small, mutex-protected bounded byte ring buffer. Once full
// it keeps only the most recent stderrRingCapacity bytes (oldest bytes are
// discarded), matching the design's "last 4KB" requirement.
type ringBuffer struct {
	mu   sync.Mutex
	buf  []byte
	cap  int
}

func newRingBuffer(capacity int) *ringBuffer {
	return &ringBuffer{cap: capacity}
}

// Write appends p, trimming from the front if the buffer would exceed its
// capacity. Write never fails (it implements a subset of io.Writer's
// contract intentionally) -- diagnostic capture must never block or error
// out the run.
func (r *ringBuffer) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.buf = append(r.buf, p...)
	if len(r.buf) > r.cap {
		r.buf = r.buf[len(r.buf)-r.cap:]
	}
	return len(p), nil
}

// Snapshot returns a copy of the buffer's current contents.
func (r *ringBuffer) Snapshot() []byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]byte, len(r.buf))
	copy(out, r.buf)
	return out
}
