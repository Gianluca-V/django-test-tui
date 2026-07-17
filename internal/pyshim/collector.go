package pyshim

import "strings"

// OutputCollector reassembles chunked stdout/stderr events (each capped at
// 32KB per event by the shim's capture pipeline) back into the full
// per-test output, keyed by test id and channel. Events must be fed in
// stream order; non-stdout/stderr events are ignored.
type OutputCollector struct {
	stdout map[string]*strings.Builder
	stderr map[string]*strings.Builder
}

// NewOutputCollector returns an empty OutputCollector.
func NewOutputCollector() *OutputCollector {
	return &OutputCollector{
		stdout: make(map[string]*strings.Builder),
		stderr: make(map[string]*strings.Builder),
	}
}

// Add feeds one decoded Event into the collector.
func (c *OutputCollector) Add(ev Event) {
	switch ev.Event {
	case EventStdout:
		appendChunk(c.stdout, ev.ID, ev.Data)
	case EventStderr:
		appendChunk(c.stderr, ev.ID, ev.Data)
	}
}

func appendChunk(m map[string]*strings.Builder, id, data string) {
	b, ok := m[id]
	if !ok {
		b = &strings.Builder{}
		m[id] = b
	}
	b.WriteString(data)
}

// Stdout returns the fully reassembled stdout captured for the given test
// id, or "" if none was ever recorded.
func (c *OutputCollector) Stdout(id string) string { return readChunk(c.stdout, id) }

// Stderr returns the fully reassembled stderr captured for the given test
// id, or "" if none was ever recorded.
func (c *OutputCollector) Stderr(id string) string { return readChunk(c.stderr, id) }

func readChunk(m map[string]*strings.Builder, id string) string {
	if b, ok := m[id]; ok {
		return b.String()
	}
	return ""
}
