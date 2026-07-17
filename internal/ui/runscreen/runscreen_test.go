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

// TestUpdate_Detail_ReassemblesChunkedStdoutInStreamOrder covers 1f's core
// full-capture requirement: stdout/stderr NDJSON events for a test are
// chunked (32KB cap, see design: NDJSON transport channel) and must be
// reassembled in stream order -- and this must happen for a PASSING test
// too (spec: verbose-output, "pass-case output not suppressed").
func TestUpdate_Detail_ReassemblesChunkedStdoutInStreamOrder(t *testing.T) {
	m := New([]string{"app.tests.A.test_one"}, 1, make(chan pyshim.Event))

	m, _ = m.Update(EventBatchMsg{
		Gen: 1,
		Events: []pyshim.Event{
			{Event: pyshim.EventTestStart, ID: "app.tests.A.test_one"},
			{Event: pyshim.EventStdout, ID: "app.tests.A.test_one", Data: "hello "},
			{Event: pyshim.EventStdout, ID: "app.tests.A.test_one", Data: "world\n"},
			{Event: pyshim.EventStderr, ID: "app.tests.A.test_one", Data: "warn: x\n"},
			{Event: pyshim.EventTestEnd, ID: "app.tests.A.test_one", Outcome: pyshim.OutcomePass, DurationMs: 5},
		},
	})

	d, ok := m.Detail("app.tests.A.test_one")
	if !ok {
		t.Fatalf("Detail() ok = false, want true")
	}
	if d.Stdout != "hello world\n" {
		t.Fatalf("Detail().Stdout = %q, want %q (chunks reassembled in stream order)", d.Stdout, "hello world\n")
	}
	if d.Stderr != "warn: x\n" {
		t.Fatalf("Detail().Stderr = %q, want %q", d.Stderr, "warn: x\n")
	}
	if d.Status != StatusPass {
		t.Fatalf("Detail().Status = %v, want StatusPass -- captured output must not be suppressed on PASS", d.Status)
	}
	if d.DurationMs != 5 {
		t.Fatalf("Detail().DurationMs = %d, want 5", d.DurationMs)
	}
}

// TestUpdate_Detail_CapturesTracebackOnFailure triangulates against a
// failing outcome: the traceback carried by test_end must be stored on the
// detail record.
func TestUpdate_Detail_CapturesTracebackOnFailure(t *testing.T) {
	m := New([]string{"app.tests.A.test_two"}, 1, make(chan pyshim.Event))

	m, _ = m.Update(EventBatchMsg{
		Gen: 1,
		Events: []pyshim.Event{
			{Event: pyshim.EventTestStart, ID: "app.tests.A.test_two"},
			{
				Event: pyshim.EventTestEnd, ID: "app.tests.A.test_two",
				Outcome: pyshim.OutcomeFail, DurationMs: 3,
				Traceback: "Traceback (most recent call last):\nAssertionError: boom",
			},
		},
	})

	d, ok := m.Detail("app.tests.A.test_two")
	if !ok {
		t.Fatalf("Detail() ok = false, want true")
	}
	if d.Status != StatusFail {
		t.Fatalf("Detail().Status = %v, want StatusFail", d.Status)
	}
	if d.Traceback != "Traceback (most recent call last):\nAssertionError: boom" {
		t.Fatalf("Detail().Traceback = %q, unexpected", d.Traceback)
	}
}

// TestUpdate_Detail_UnknownID_ReturnsNotFound proves Detail() reports a
// clean not-found for an id that never had any events applied.
func TestUpdate_Detail_UnknownID_ReturnsNotFound(t *testing.T) {
	m := New([]string{"app.tests.A.test_one"}, 1, make(chan pyshim.Event))

	if _, ok := m.Detail("app.tests.A.test_one"); ok {
		t.Fatalf("Detail() ok = true for an id with no events yet, want false")
	}
	if _, ok := m.Detail("does.not.exist"); ok {
		t.Fatalf("Detail() ok = true for an unknown id, want false")
	}
}

// TestModel_CursorMovement_UpDownKeysClampToRowBounds covers the "open from
// run screen (enter on a test row)" requirement's prerequisite: the run
// screen must track which row is selected, moving with up/down and never
// going out of bounds.
func TestModel_CursorMovement_UpDownKeysClampToRowBounds(t *testing.T) {
	m := New([]string{"a", "b", "c"}, 1, make(chan pyshim.Event))

	if got := m.SelectedID(); got != "a" {
		t.Fatalf("SelectedID() before any movement = %q, want %q (cursor starts at row 0)", got, "a")
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if got := m.SelectedID(); got != "a" {
		t.Fatalf("SelectedID() after up at row 0 = %q, want %q (clamped)", got, "a")
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if got := m.SelectedID(); got != "b" {
		t.Fatalf("SelectedID() after one down = %q, want %q", got, "b")
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown}) // one past the last row
	if got := m.SelectedID(); got != "c" {
		t.Fatalf("SelectedID() after moving past the last row = %q, want %q (clamped)", got, "c")
	}
}

// TestModel_SelectedID_NoRows_ReturnsEmpty proves SelectedID is safe on an
// empty (or zero-value) run screen.
func TestModel_SelectedID_NoRows_ReturnsEmpty(t *testing.T) {
	var m Model
	if got := m.SelectedID(); got != "" {
		t.Fatalf("SelectedID() on zero-value Model = %q, want empty", got)
	}
}

// TestModel_FailedIDs_FiltersToFailedErroredUnexpectedSuccess covers
// rerun-failed's failure-set definition (design: "builds the failed-set
// selection (failed/errored/unexpected_success)"): pass/skip/expected_failure
// must never be included, and row order is preserved.
func TestModel_FailedIDs_FiltersToFailedErroredUnexpectedSuccess(t *testing.T) {
	m := New([]string{"t1", "t2", "t3", "t4", "t5", "t6"}, 1, make(chan pyshim.Event))
	m, _ = m.Update(EventBatchMsg{Gen: 1, Events: []pyshim.Event{
		{Event: pyshim.EventTestEnd, ID: "t1", Outcome: pyshim.OutcomePass},
		{Event: pyshim.EventTestEnd, ID: "t2", Outcome: pyshim.OutcomeFail},
		{Event: pyshim.EventTestEnd, ID: "t3", Outcome: pyshim.OutcomeError},
		{Event: pyshim.EventTestEnd, ID: "t4", Outcome: pyshim.OutcomeSkip},
		{Event: pyshim.EventTestEnd, ID: "t5", Outcome: pyshim.OutcomeExpectedFailure},
		{Event: pyshim.EventTestEnd, ID: "t6", Outcome: pyshim.OutcomeUnexpectedSuccess},
	}})

	got := m.FailedIDs()
	want := []string{"t2", "t3", "t6"}
	if len(got) != len(want) {
		t.Fatalf("FailedIDs() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("FailedIDs() = %v, want %v", got, want)
		}
	}
}

// TestModel_FailedIDs_AllGreen_IsEmpty covers the "empty-failed-set edge
// (all green -> no-op)" scenario at the tracking layer.
func TestModel_FailedIDs_AllGreen_IsEmpty(t *testing.T) {
	m := New([]string{"t1", "t2"}, 1, make(chan pyshim.Event))
	m, _ = m.Update(EventBatchMsg{Gen: 1, Events: []pyshim.Event{
		{Event: pyshim.EventTestEnd, ID: "t1", Outcome: pyshim.OutcomePass},
		{Event: pyshim.EventTestEnd, ID: "t2", Outcome: pyshim.OutcomePass},
	}})

	if got := m.FailedIDs(); len(got) != 0 {
		t.Fatalf("FailedIDs() = %v, want empty (all green)", got)
	}
}

// TestState_IsTerminal covers the rerun-failed gate: rerun-failed is only
// available "on the run screen after a terminal state" (task 1f.2).
func TestState_IsTerminal(t *testing.T) {
	tests := []struct {
		state State
		want  bool
	}{
		{StateIdle, false},
		{StateRunning, false},
		{StateCompleted, true},
		{StateCancelled, true},
		{StateIncomplete, true},
	}
	for _, tt := range tests {
		if got := tt.state.IsTerminal(); got != tt.want {
			t.Errorf("State(%v).IsTerminal() = %v, want %v", tt.state, got, tt.want)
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
