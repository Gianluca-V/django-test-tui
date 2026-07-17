package pyshim

import (
	"strings"
	"testing"
)

func TestOutputCollector_ReassemblesChunkedStdoutInOrder(t *testing.T) {
	// A test writes more than the 32KB per-event cap; the shim splits it
	// across multiple sequential stdout events sharing the same id. The
	// collector must reassemble them, consumed in stream order, back into
	// the original content.
	chunk1 := strings.Repeat("a", 32*1024)
	chunk2 := strings.Repeat("b", 32*1024)
	chunk3 := "tail"

	c := NewOutputCollector()
	c.Add(Event{Event: EventStdout, ID: "app.tests.T.test_big", Data: chunk1})
	c.Add(Event{Event: EventStdout, ID: "app.tests.T.test_big", Data: chunk2})
	c.Add(Event{Event: EventStdout, ID: "app.tests.T.test_big", Data: chunk3})

	got := c.Stdout("app.tests.T.test_big")
	want := chunk1 + chunk2 + chunk3
	if got != want {
		t.Fatalf("Stdout() length = %d, want %d (reassembly mismatch)", len(got), len(want))
	}
}

func TestOutputCollector_KeepsStdoutAndStderrAndTestsSeparate(t *testing.T) {
	c := NewOutputCollector()
	c.Add(Event{Event: EventStdout, ID: "t1", Data: "out-t1"})
	c.Add(Event{Event: EventStderr, ID: "t1", Data: "err-t1"})
	c.Add(Event{Event: EventStdout, ID: "t2", Data: "out-t2"})
	c.Add(Event{Event: EventTestEnd, ID: "t1", Outcome: OutcomePass}) // ignored by collector

	if got := c.Stdout("t1"); got != "out-t1" {
		t.Errorf("Stdout(t1) = %q, want %q", got, "out-t1")
	}
	if got := c.Stderr("t1"); got != "err-t1" {
		t.Errorf("Stderr(t1) = %q, want %q", got, "err-t1")
	}
	if got := c.Stdout("t2"); got != "out-t2" {
		t.Errorf("Stdout(t2) = %q, want %q", got, "out-t2")
	}
	if got := c.Stderr("t2"); got != "" {
		t.Errorf("Stderr(t2) = %q, want empty (no stderr ever added for t2)", got)
	}
}

func TestOutputCollector_UnknownIDReturnsEmpty(t *testing.T) {
	c := NewOutputCollector()
	if got := c.Stdout("never-seen"); got != "" {
		t.Errorf("Stdout(never-seen) = %q, want empty", got)
	}
}
