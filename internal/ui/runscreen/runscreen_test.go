package runscreen

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/pyshim"
)

func selectionRows(ids ...string) []Row {
	rows := make([]Row, len(ids))
	for i, id := range ids {
		rows[i] = Row{ID: id, Status: StatusPending}
	}
	return rows
}

func TestNew_SeedsRowsPendingFromSelection(t *testing.T) {
	m := New([]string{"app.tests.A.test_one", "app.tests.A.test_two"}, 1, make(chan pyshim.Event))

	if m.State() != StateRunning {
		t.Fatalf("State() = %v, want StateRunning", m.State())
	}
	got := m.Rows()
	want := selectionRows("app.tests.A.test_one", "app.tests.A.test_two")
	if len(got) != len(want) {
		t.Fatalf("Rows() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("Rows()[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
	if m.Total() != 2 {
		t.Fatalf("Total() = %d, want 2 (seeded from selection count)", m.Total())
	}
}

func TestZeroValueModel_IsIdle(t *testing.T) {
	var m Model
	if m.State() != StateIdle {
		t.Fatalf("zero-value State() = %v, want StateIdle", m.State())
	}
}

func TestUpdate_EventBatch_TestStartThenTestEnd_TransitionsRowStatus(t *testing.T) {
	m := New([]string{"app.tests.A.test_one"}, 7, make(chan pyshim.Event))

	m, _ = m.Update(EventBatchMsg{
		Gen: 7,
		Events: []pyshim.Event{
			{Event: pyshim.EventTestStart, ID: "app.tests.A.test_one"},
		},
	})
	if got := m.Rows()[0].Status; got != StatusRunning {
		t.Fatalf("status after test_start = %v, want StatusRunning", got)
	}

	m, _ = m.Update(EventBatchMsg{
		Gen: 7,
		Events: []pyshim.Event{
			{Event: pyshim.EventTestEnd, ID: "app.tests.A.test_one", Outcome: pyshim.OutcomePass, DurationMs: 12},
		},
	})
	row := m.Rows()[0]
	if row.Status != StatusPass {
		t.Fatalf("status after test_end(pass) = %v, want StatusPass", row.Status)
	}
	if row.DurationMs != 12 {
		t.Fatalf("DurationMs = %d, want 12", row.DurationMs)
	}
}

func TestUpdate_EventBatch_OutcomeMapping(t *testing.T) {
	tests := []struct {
		outcome pyshim.Outcome
		want    Status
	}{
		{pyshim.OutcomePass, StatusPass},
		{pyshim.OutcomeFail, StatusFail},
		{pyshim.OutcomeError, StatusError},
		{pyshim.OutcomeSkip, StatusSkip},
		{pyshim.OutcomeExpectedFailure, StatusExpectedFailure},
		{pyshim.OutcomeUnexpectedSuccess, StatusUnexpectedSuccess},
	}

	for _, tt := range tests {
		t.Run(string(tt.outcome), func(t *testing.T) {
			m := New([]string{"t"}, 1, make(chan pyshim.Event))
			m, _ = m.Update(EventBatchMsg{
				Gen:    1,
				Events: []pyshim.Event{{Event: pyshim.EventTestEnd, ID: "t", Outcome: tt.outcome}},
			})
			if got := m.Rows()[0].Status; got != tt.want {
				t.Errorf("outcome %q => status %v, want %v", tt.outcome, got, tt.want)
			}
		})
	}
}

func TestUpdate_EventBatch_SuiteBuiltSetsAuthoritativeTotal(t *testing.T) {
	// Empty selection means "run everything" -- Total() starts at the
	// seeded (zero) count until suite_built arrives.
	m := New(nil, 1, make(chan pyshim.Event))
	if m.Total() != 0 {
		t.Fatalf("Total() before suite_built = %d, want 0", m.Total())
	}

	m, _ = m.Update(EventBatchMsg{
		Gen:    1,
		Events: []pyshim.Event{{Event: pyshim.EventSuiteBuilt, Total: 42}},
	})
	if m.Total() != 42 {
		t.Fatalf("Total() after suite_built{total:42} = %d, want 42", m.Total())
	}
}

func TestUpdate_EventBatch_UnknownID_UpsertsNewRow(t *testing.T) {
	// A full-suite run (empty selection) has no preseeded rows -- rows are
	// created on demand as test_start events for previously-unknown ids
	// arrive.
	m := New(nil, 1, make(chan pyshim.Event))
	if len(m.Rows()) != 0 {
		t.Fatalf("Rows() before any event = %v, want empty", m.Rows())
	}

	m, _ = m.Update(EventBatchMsg{
		Gen:    1,
		Events: []pyshim.Event{{Event: pyshim.EventTestStart, ID: "app.tests.A.test_dynamic"}},
	})
	rows := m.Rows()
	if len(rows) != 1 || rows[0].ID != "app.tests.A.test_dynamic" || rows[0].Status != StatusRunning {
		t.Fatalf("Rows() after test_start on unknown id = %+v, want one running row", rows)
	}
}

func TestUpdate_EventBatch_RunEnd_SetsCompletedAndCounts(t *testing.T) {
	m := New([]string{"t"}, 1, make(chan pyshim.Event))

	m, cmd := m.Update(EventBatchMsg{
		Gen: 1,
		Events: []pyshim.Event{
			{Event: pyshim.EventRunEnd, Passed: 3, Failed: 1, Errored: 1, Skipped: 2, ExpectedFailures: 1, UnexpectedSuccesses: 1},
		},
	})

	if m.State() != StateCompleted {
		t.Fatalf("State() after run_end = %v, want StateCompleted", m.State())
	}
	want := Counts{Passed: 3, Failed: 1, Errored: 1, Skipped: 2, ExpectedFailures: 1, UnexpectedSuccesses: 1}
	if got := m.Counts(); got != want {
		t.Fatalf("Counts() = %+v, want %+v", got, want)
	}
	if cmd != nil {
		t.Fatalf("Update() returned a non-nil cmd for a non-closed batch ending in run_end, want nil (no re-issue needed once run_end/completed unless the channel also reports closed)")
	}
}

func TestUpdate_EventBatch_StaleGen_IsIgnored(t *testing.T) {
	m := New([]string{"t"}, 5, make(chan pyshim.Event))

	updated, cmd := m.Update(EventBatchMsg{
		Gen:    4, // stale -- belongs to a superseded/cancelled run
		Events: []pyshim.Event{{Event: pyshim.EventTestStart, ID: "t"}},
	})

	if updated.Rows()[0].Status != StatusPending {
		t.Fatalf("stale-gen event mutated row status to %v, want it ignored (still StatusPending)", updated.Rows()[0].Status)
	}
	if cmd != nil {
		t.Fatalf("Update() on a stale-gen batch returned a non-nil cmd, want nil (must not re-issue on the superseded run's behalf)")
	}
	_ = m
}

func TestUpdate_EventBatch_Closed_NoCancelRequested_MarksIncomplete(t *testing.T) {
	m := New([]string{"t"}, 1, make(chan pyshim.Event))

	m, cmd := m.Update(EventBatchMsg{Gen: 1, Closed: true})

	if m.State() != StateIncomplete {
		t.Fatalf("State() after closed-without-run_end, no cancel = %v, want StateIncomplete", m.State())
	}
	if cmd != nil {
		t.Fatalf("Update() on a closed batch returned a non-nil cmd, want nil (no busy loop against a closed channel)")
	}
}

func TestUpdate_EventBatch_Closed_AfterCancelRequested_MarksCancelled(t *testing.T) {
	m := New([]string{"t"}, 3, make(chan pyshim.Event))

	m, _ = m.Update(CancelRequestedMsg{Gen: 3})
	m, cmd := m.Update(EventBatchMsg{Gen: 3, Closed: true})

	if m.State() != StateCancelled {
		t.Fatalf("State() after closed following a cancel request = %v, want StateCancelled", m.State())
	}
	if cmd != nil {
		t.Fatalf("Update() on a closed batch returned a non-nil cmd, want nil")
	}
}

func TestUpdate_CancelRequested_StaleGen_IsIgnored(t *testing.T) {
	m := New([]string{"t"}, 9, make(chan pyshim.Event))

	m, _ = m.Update(CancelRequestedMsg{Gen: 8})
	m, _ = m.Update(EventBatchMsg{Gen: 9, Closed: true})

	if m.State() != StateIncomplete {
		t.Fatalf("State() = %v, want StateIncomplete (the stale cancel request must not have been applied)", m.State())
	}
}

func TestUpdate_EventBatch_NotClosed_ReissuesWaitForEvents(t *testing.T) {
	ch := make(chan pyshim.Event, 1)
	m := New([]string{"t"}, 1, ch)

	_, cmd := m.Update(EventBatchMsg{Gen: 1, Events: []pyshim.Event{{Event: pyshim.EventTestStart, ID: "t"}}})
	if cmd == nil {
		t.Fatalf("Update() on a non-closed batch returned a nil cmd, want a re-issued WaitForEvents")
	}

	ch <- pyshim.Event{Event: pyshim.EventTestEnd, ID: "t", Outcome: pyshim.OutcomePass}
	close(ch)

	msg := cmd()
	batch, ok := msg.(EventBatchMsg)
	if !ok {
		t.Fatalf("re-issued cmd() = %T, want EventBatchMsg", msg)
	}
	if len(batch.Events) != 1 || batch.Events[0].Event != pyshim.EventTestEnd {
		t.Fatalf("re-issued cmd() batch = %+v, want the queued test_end event", batch.Events)
	}
	if !batch.Closed {
		t.Fatalf("re-issued cmd() Closed = false, want true (channel was closed right after the queued event)")
	}
}

func TestWaitForEvents_DrainsUpToMaxPerCycle(t *testing.T) {
	ch := make(chan pyshim.Event, 100)
	for i := 0; i < 100; i++ {
		ch <- pyshim.Event{Event: pyshim.EventStdout}
	}

	msg := WaitForEvents(ch, 2)()
	batch, ok := msg.(EventBatchMsg)
	if !ok {
		t.Fatalf("WaitForEvents()() = %T, want EventBatchMsg", msg)
	}
	if len(batch.Events) != maxDrainPerCycle {
		t.Fatalf("len(batch.Events) = %d, want %d (bounded drain per cycle)", len(batch.Events), maxDrainPerCycle)
	}
	if batch.Closed {
		t.Fatalf("batch.Closed = true, want false (channel still has 36 buffered events left)")
	}
	if batch.Gen != 2 {
		t.Fatalf("batch.Gen = %d, want 2", batch.Gen)
	}
}

func TestWaitForEvents_ClosedEmptyChannel_EmitsClosedNoReissueSignal(t *testing.T) {
	ch := make(chan pyshim.Event)
	close(ch)

	msg := WaitForEvents(ch, 1)()
	batch, ok := msg.(EventBatchMsg)
	if !ok {
		t.Fatalf("WaitForEvents()() on a closed empty channel = %T, want EventBatchMsg", msg)
	}
	if !batch.Closed {
		t.Fatalf("batch.Closed = false, want true")
	}
	if len(batch.Events) != 0 {
		t.Fatalf("batch.Events = %v, want empty", batch.Events)
	}
}

// TestUpdate_ClosedBatch_NeverReissues_NoBusyLoop is the explicit busy-loop
// regression guard: repeatedly feeding a closed-channel-terminal EventBatchMsg
// into Update must never return a non-nil cmd, however many times it's
// called.
func TestUpdate_ClosedBatch_NeverReissues_NoBusyLoop(t *testing.T) {
	m := New([]string{"t"}, 1, make(chan pyshim.Event))
	m, cmd := m.Update(EventBatchMsg{Gen: 1, Closed: true})
	if cmd != nil {
		t.Fatalf("first closed Update() cmd != nil, want nil")
	}

	for i := 0; i < 5; i++ {
		var got tea.Cmd
		m, got = m.Update(EventBatchMsg{Gen: 1, Closed: true})
		if got != nil {
			t.Fatalf("iteration %d: closed Update() cmd != nil, want nil (busy loop risk)", i)
		}
	}
}

func TestModel_Completed_CountsOnlyTerminalRows(t *testing.T) {
	m := New([]string{"a", "b", "c"}, 1, make(chan pyshim.Event))
	m, _ = m.Update(EventBatchMsg{Gen: 1, Events: []pyshim.Event{
		{Event: pyshim.EventTestStart, ID: "a"},
		{Event: pyshim.EventTestEnd, ID: "a", Outcome: pyshim.OutcomePass},
		{Event: pyshim.EventTestStart, ID: "b"},
	}})

	if got := m.Completed(); got != 1 {
		t.Fatalf("Completed() = %d, want 1 (only %q reached a terminal outcome)", got, "a")
	}
}
