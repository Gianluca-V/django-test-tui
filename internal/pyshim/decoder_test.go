package pyshim

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
)

func readAllEvents(t *testing.T, r io.Reader) ([]Event, *Decoder) {
	t.Helper()
	dec := NewDecoder(r)
	var events []Event
	for {
		ev, err := dec.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("unexpected decode error: %v", err)
		}
		events = append(events, ev)
	}
	return events, dec
}

func TestDecoder_GoldenRun(t *testing.T) {
	data, err := os.ReadFile("testdata/golden_run.ndjson")
	if err != nil {
		t.Fatalf("read golden file: %v", err)
	}

	events, dec := readAllEvents(t, bytes.NewReader(data))

	wantEventOrder := []EventType{
		EventRunStart,
		EventSuiteBuilt,
		EventTestStart,
		EventStdout,
		EventTestEnd,
		EventTestStart,
		EventTestEnd,
		EventRunEnd,
	}
	if len(events) != len(wantEventOrder) {
		t.Fatalf("got %d events, want %d: %+v", len(events), len(wantEventOrder), events)
	}
	for i, want := range wantEventOrder {
		if events[i].Event != want {
			t.Errorf("event[%d] = %q, want %q", i, events[i].Event, want)
		}
		if events[i].V != SchemaVersion {
			t.Errorf("event[%d].V = %d, want %d", i, events[i].V, SchemaVersion)
		}
		if events[i].RunID != "11111111-1111-1111-1111-111111111111" {
			t.Errorf("event[%d].RunID = %q, want run_id preserved", i, events[i].RunID)
		}
	}

	suiteBuilt := events[1]
	if suiteBuilt.Total != 2 {
		t.Errorf("suite_built.Total = %d, want 2", suiteBuilt.Total)
	}

	stdoutEvent := events[3]
	if stdoutEvent.ID != "app.tests.ExampleTest.test_one" {
		t.Errorf("stdout.ID = %q, want test_one id", stdoutEvent.ID)
	}
	if stdoutEvent.Data != "hello\n" {
		t.Errorf("stdout.Data = %q, want %q", stdoutEvent.Data, "hello\n")
	}

	passEnd := events[4]
	if passEnd.Outcome != OutcomePass {
		t.Errorf("test_end[0].Outcome = %q, want pass", passEnd.Outcome)
	}
	if passEnd.DurationMs != 5 {
		t.Errorf("test_end[0].DurationMs = %d, want 5", passEnd.DurationMs)
	}

	failEnd := events[6]
	if failEnd.Outcome != OutcomeFail {
		t.Errorf("test_end[1].Outcome = %q, want fail", failEnd.Outcome)
	}
	if failEnd.Traceback == "" {
		t.Errorf("test_end[1].Traceback empty, want traceback text")
	}

	runEnd := events[7]
	if runEnd.Passed != 1 || runEnd.Failed != 1 {
		t.Errorf("run_end = %+v, want passed=1 failed=1", runEnd)
	}

	if dec.MalformedCount() != 0 {
		t.Errorf("MalformedCount() = %d, want 0 for a clean golden file", dec.MalformedCount())
	}
}

func TestDecoder_MalformedLinesSkippedAndCounted(t *testing.T) {
	data, err := os.ReadFile("testdata/malformed.ndjson")
	if err != nil {
		t.Fatalf("read malformed file: %v", err)
	}

	events, dec := readAllEvents(t, bytes.NewReader(data))

	// Only the two structurally-valid, correctly-versioned lines should
	// surface as events; everything else is skipped-and-logged.
	if len(events) != 2 {
		t.Fatalf("got %d valid events, want 2: %+v", len(events), events)
	}
	if events[0].Event != EventRunStart {
		t.Errorf("events[0].Event = %q, want run_start", events[0].Event)
	}
	if events[1].Event != EventTestEnd {
		t.Errorf("events[1].Event = %q, want test_end", events[1].Event)
	}

	// not-json-at-all, v:2 (unsupported version), missing event field,
	// missing v field (defaults to 0) => 4 malformed lines.
	if got := dec.MalformedCount(); got != 4 {
		t.Errorf("MalformedCount() = %d, want 4", got)
	}
}

func TestDecoder_MalformedThresholdKeyedToProcessNotRunID(t *testing.T) {
	data, err := os.ReadFile("testdata/malformed_threshold.ndjson")
	if err != nil {
		t.Fatalf("read malformed_threshold file: %v", err)
	}

	_, dec := readAllEvents(t, bytes.NewReader(data))

	if got := dec.MalformedCount(); got != 5 {
		t.Fatalf("MalformedCount() = %d, want 5", got)
	}
	if !dec.MalformedThresholdCrossed() {
		t.Errorf("MalformedThresholdCrossed() = false, want true at count=5 (threshold=%d)", MalformedLineThreshold)
	}

	// The counter must be a fresh, zero-based counter for this Decoder
	// instance (i.e. keyed to the spawned process/run), not something
	// derived from a parsed run_id -- malformed lines arrive before any
	// run_id could even be parsed here, and still count.
	dec2 := NewDecoder(strings.NewReader(""))
	if got := dec2.MalformedCount(); got != 0 {
		t.Errorf("fresh Decoder MalformedCount() = %d, want 0 (counter must not leak across process instances)", got)
	}
}

func TestDecoder_ScannerBufferHandlesLinesLargerThanDefault64KB(t *testing.T) {
	// A single stdout event whose "data" field is ~40KB (within the 32KB
	// payload-cap-per-event design, but the JSON-encoded line as a whole
	// still exceeds bufio.Scanner's default 64KB MaxScanTokenSize once
	// envelope overhead is added). Without an explicit scanner.Buffer()
	// call sized per design (64KB initial / 1MB max), this would return
	// bufio.ErrTooLong and silently stop Scan().
	payload := strings.Repeat("a", 70*1024)
	line := fmt.Sprintf(`{"v":1,"event":"stdout","ts":1,"run_id":"r1","id":"t1","data":"%s"}`, payload)

	events, dec := readAllEvents(t, strings.NewReader(line+"\n"))

	if len(events) != 1 {
		t.Fatalf("got %d events, want 1 (large line must decode, not be dropped)", len(events))
	}
	if len(events[0].Data) != len(payload) {
		t.Errorf("Data length = %d, want %d", len(events[0].Data), len(payload))
	}
	if dec.MalformedCount() != 0 {
		t.Errorf("MalformedCount() = %d, want 0 for an oversized-but-valid line", dec.MalformedCount())
	}
}

func TestDecoder_EmptyLinesSkippedWithoutCountingAsMalformed(t *testing.T) {
	input := "\n{\"v\":1,\"event\":\"run_start\",\"ts\":1,\"run_id\":\"r1\"}\n\n"
	events, dec := readAllEvents(t, strings.NewReader(input))

	if len(events) != 1 {
		t.Fatalf("got %d events, want 1", len(events))
	}
	if dec.MalformedCount() != 0 {
		t.Errorf("MalformedCount() = %d, want 0 (blank lines are not malformed)", dec.MalformedCount())
	}
}
