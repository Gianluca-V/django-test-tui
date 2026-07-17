// Package runscreen implements the live-results run screen sub-model: it
// tracks per-test status as NDJSON events arrive, seeded progress from the
// static selection until the shim reports the authoritative suite total,
// and the terminal states a run can end in (completed, cancelled,
// incomplete). It is routed by the root ui.Model the same way the tree
// sub-model already is (see design: "Screen/navigation").
package runscreen

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/pyshim"
)

// maxDrainPerCycle bounds how many buffered events WaitForEvents drains in
// a single call, so one Update call absorbs a burst instead of issuing one
// tea.Msg per re-issued Cmd (see design: Concurrency & cancellation).
const maxDrainPerCycle = 64

// Status is the live per-test status shown in the run screen.
type Status int

// Status values. StatusPending is the zero value: a seeded row that hasn't
// started yet.
const (
	StatusPending Status = iota
	StatusRunning
	StatusPass
	StatusFail
	StatusError
	StatusSkip
	StatusExpectedFailure
	StatusUnexpectedSuccess
)

func (s Status) glyph() string {
	switch s {
	case StatusPending:
		return "[ ]"
	case StatusRunning:
		return "[.]"
	case StatusPass:
		return "[PASS]"
	case StatusFail:
		return "[FAIL]"
	case StatusError:
		return "[ERROR]"
	case StatusSkip:
		return "[SKIP]"
	case StatusExpectedFailure:
		return "[XFAIL]"
	case StatusUnexpectedSuccess:
		return "[XPASS]"
	default:
		return "[?]"
	}
}

// isTerminal reports whether s is a final per-test outcome (i.e. not still
// pending or in flight).
func (s Status) isTerminal() bool {
	return s != StatusPending && s != StatusRunning
}

// Label returns a human-readable status name for the verbose detail pane's
// header -- distinct from glyph(), which renders the bracketed run-screen
// row marker (e.g. "[PASS]").
func (s Status) Label() string {
	switch s {
	case StatusPending:
		return "PENDING"
	case StatusRunning:
		return "RUNNING"
	case StatusPass:
		return "PASS"
	case StatusFail:
		return "FAIL"
	case StatusError:
		return "ERROR"
	case StatusSkip:
		return "SKIP"
	case StatusExpectedFailure:
		return "EXPECTED_FAILURE"
	case StatusUnexpectedSuccess:
		return "UNEXPECTED_SUCCESS"
	default:
		return "?"
	}
}

// isFailure reports whether s belongs to the rerun-failed failure set:
// failed, errored, or unexpected_success (see design: "builds the
// failed-set selection (failed/errored/unexpected_success)"). skip and
// expected_failure are deliberately excluded -- they are not failures.
func (s Status) isFailure() bool {
	return s == StatusFail || s == StatusError || s == StatusUnexpectedSuccess
}

// State is the run screen's overall lifecycle state.
type State int

// State values. StateIdle is the zero value: no run has been started yet
// (the placeholder Model{} the root model holds before the first run).
const (
	StateIdle State = iota
	StateRunning
	StateCompleted
	StateCancelled
	StateIncomplete
)

// IsTerminal reports whether s is a final run lifecycle state (not Idle or
// Running). Actions that only make sense once a run has finished --
// rerun-failed, most notably -- gate on this (task 1f.2: "keybinding on the
// run screen after a terminal state").
func (s State) IsTerminal() bool {
	return s != StateIdle && s != StateRunning
}

// Row is one test's live status, in selection (or first-seen) order.
type Row struct {
	ID         string
	Status     Status
	DurationMs int64
}

// Counts mirrors run_end's aggregate outcome counters 1:1 (see design: NDJSON
// event schema).
type Counts struct {
	Passed              int
	Failed              int
	Errored             int
	Skipped             int
	ExpectedFailures    int
	UnexpectedSuccesses int
}

// TestDetail is one test's full captured detail, sourced from the same
// event stream that drives Row status: outcome/duration/traceback, plus
// stdout/stderr reassembled in stream order from their chunked NDJSON
// events (capped at 32KB per event, see design: NDJSON transport channel).
// Captured even for a PASSING test -- verbose-output's core requirement is
// that pass-case output is never suppressed. This is the source the
// internal/ui/verbose detail pane renders.
type TestDetail struct {
	ID         string
	Status     Status
	DurationMs int64
	Traceback  string
	Stdout     string
	Stderr     string
}

// KeyMap is the run screen's own key bindings: moving the cursor over rows
// (used to select which row "enter" opens as a verbose detail, see
// internal/ui's OpenDetail keybinding). Mirrors the tree component's own
// KeyMap pattern.
type KeyMap struct {
	Up   key.Binding
	Down key.Binding
}

// DefaultKeyMap returns the run screen's default key bindings.
func DefaultKeyMap() KeyMap {
	return KeyMap{
		Up:   key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑/k", "up")),
		Down: key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓/j", "down")),
	}
}

// EventBatchMsg is produced by WaitForEvents: a drained batch of decoded
// NDJSON events, plus whether the source channel is now closed. Gen ties
// the batch to the run generation it belongs to -- a batch whose Gen
// doesn't match the Model's current generation is stale (from a
// superseded/cancelled run) and is dropped by Update without mutating
// state or re-issuing WaitForEvents.
type EventBatchMsg struct {
	Gen    int
	Events []pyshim.Event
	Closed bool
}

// CancelRequestedMsg marks that the user asked to cancel the run identified
// by Gen. It only flips a flag used to disambiguate a later Closed batch
// (StateCancelled vs StateIncomplete) -- the actual process-tree kill
// dispatch is a separate tea.Cmd the caller issues alongside this message
// (Update must never block on I/O).
type CancelRequestedMsg struct {
	Gen int
}

// Model is the run screen's Bubble Tea sub-model.
type Model struct {
	keys KeyMap

	gen    int
	events <-chan pyshim.Event

	rows   []Row
	index  map[string]int
	cursor int

	// details accumulates per-test capture (TestDetail) alongside rows, as
	// the same events fold in -- the internal/ui/verbose detail pane reads
	// this via Detail(id). Keyed by the same dotted-path id as rows/index.
	details map[string]*TestDetail

	seededTotal int
	total       int

	state           State
	cancelRequested bool
	counts          Counts

	spinner spinner.Model
}

// New starts a fresh run screen for a newly-dispatched run. gen identifies
// this run's generation (see EventBatchMsg.Gen). selection seeds Pending
// rows in selection order; an empty selection means "run everything" -- no
// rows are seeded, and rows are created on demand as test_start events for
// previously-unknown ids arrive. events is the channel WaitForEvents drains.
func New(selection []string, gen int, events <-chan pyshim.Event) Model {
	m := Model{
		keys:        DefaultKeyMap(),
		gen:         gen,
		events:      events,
		index:       make(map[string]int, len(selection)),
		details:     make(map[string]*TestDetail, len(selection)),
		seededTotal: len(selection),
		state:       StateRunning,
		spinner:     spinner.New(spinner.WithSpinner(spinner.MiniDot)),
	}
	for _, id := range selection {
		m.index[id] = len(m.rows)
		m.rows = append(m.rows, Row{ID: id, Status: StatusPending})
	}
	return m
}

// Gen returns the run generation this Model was created for.
func (m Model) Gen() int { return m.gen }

// State returns the run screen's current lifecycle state.
func (m Model) State() State { return m.state }

// Rows returns a snapshot of the current rows, in selection (or
// first-seen) order. Callers cannot mutate Model state through it.
func (m Model) Rows() []Row {
	rows := make([]Row, len(m.rows))
	copy(rows, m.rows)
	return rows
}

// Counts returns the run_end aggregate counters (zero value until run_end
// arrives).
func (m Model) Counts() Counts { return m.counts }

// Total returns the authoritative suite total once suite_built has arrived,
// or the seeded selection count until then (see design: NDJSON event
// schema, "the UI seeds provisional progress from the static-discovery
// selection count until suite_built arrives").
func (m Model) Total() int {
	if m.total > 0 {
		return m.total
	}
	return m.seededTotal
}

// Completed returns how many rows have reached a terminal status.
func (m Model) Completed() int {
	n := 0
	for _, r := range m.rows {
		if r.Status.isTerminal() {
			n++
		}
	}
	return n
}

// Detail returns the full captured detail for id -- outcome, duration,
// traceback, and reassembled stdout/stderr -- and whether anything has
// been captured for it yet. ok is false for an id no event has ever
// touched (e.g. a row that was seeded from the selection but never
// started).
func (m Model) Detail(id string) (TestDetail, bool) {
	d, ok := m.details[id]
	if !ok {
		return TestDetail{}, false
	}
	return *d, true
}

// SelectedID returns the id of the row currently under the cursor, or ""
// if there are no rows (including the zero-value Model).
func (m Model) SelectedID() string {
	if m.cursor < 0 || m.cursor >= len(m.rows) {
		return ""
	}
	return m.rows[m.cursor].ID
}

// FailedIDs returns the ids of every row in the rerun-failed failure set
// (failed, errored, or unexpected_success -- see Status.isFailure), in row
// order. Returns nil (len 0) when every row is green, which callers treat
// as the "nothing to rerun" edge case.
func (m Model) FailedIDs() []string {
	var ids []string
	for _, r := range m.rows {
		if r.Status.isFailure() {
			ids = append(ids, r.ID)
		}
	}
	return ids
}

// SpinnerTick returns the tea.Cmd that starts the spinner animation.
// Callers issue this once, right after New(), alongside WaitForEvents.
func (m Model) SpinnerTick() tea.Cmd { return m.spinner.Tick }

// WaitForEvents drains up to maxDrainPerCycle currently-buffered events off
// ch per call, so one Update call absorbs a burst instead of one tea.Msg
// per re-issued Cmd. Termination uses v, ok := <-ch: once ch is closed, it
// returns Closed: true -- callers (Update) must never re-issue
// WaitForEvents after observing Closed: true, or the program would
// busy-loop against an already-closed channel.
func WaitForEvents(ch <-chan pyshim.Event, gen int) tea.Cmd {
	return func() tea.Msg {
		first, ok := <-ch
		if !ok {
			return EventBatchMsg{Gen: gen, Closed: true}
		}

		batch := make([]pyshim.Event, 0, maxDrainPerCycle)
		batch = append(batch, first)
		for len(batch) < maxDrainPerCycle {
			select {
			case ev, ok := <-ch:
				if !ok {
					return EventBatchMsg{Gen: gen, Events: batch, Closed: true}
				}
				batch = append(batch, ev)
			default:
				return EventBatchMsg{Gen: gen, Events: batch}
			}
		}
		return EventBatchMsg{Gen: gen, Events: batch}
	}
}

// Update satisfies the sub-model Update contract used by the root ui.Model.
func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case EventBatchMsg:
		if msg.Gen != m.gen {
			// Stale: this batch belongs to a superseded/cancelled run's
			// channel. Drop it and, critically, do not re-issue
			// WaitForEvents on that channel's behalf -- the caller that
			// started the newer run owns issuing its own WaitForEvents.
			return m, nil
		}

		for _, ev := range msg.Events {
			m.applyEvent(ev)
		}

		if msg.Closed {
			m.finalizeTerminalState()
			// Terminal: never re-issue WaitForEvents against a closed
			// channel (busy-loop guard).
			return m, nil
		}

		if m.state != StateRunning {
			return m, nil
		}
		return m, WaitForEvents(m.events, m.gen)

	case CancelRequestedMsg:
		if msg.Gen != m.gen {
			return m, nil
		}
		m.cancelRequested = true
		return m, nil

	case spinner.TickMsg:
		if m.state != StateRunning {
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case tea.KeyMsg:
		switch {
		case key.Matches(msg, m.keys.Up):
			if m.cursor > 0 {
				m.cursor--
			}
		case key.Matches(msg, m.keys.Down):
			if m.cursor < len(m.rows)-1 {
				m.cursor++
			}
		}
		return m, nil
	}

	return m, nil
}

// applyEvent folds one decoded NDJSON event into row/aggregate state.
// run_start, stdout, and stderr have no row-level effect at this layer
// (verbose output and per-subtest detail are 1f's scope); subtest_end is
// likewise not surfaced as its own row -- only the parent's test_end,
// which already aggregates subtest outcomes by precedence per the shim's
// contract.
func (m *Model) applyEvent(ev pyshim.Event) {
	switch ev.Event {
	case pyshim.EventSuiteBuilt:
		m.total = ev.Total
	case pyshim.EventTestStart:
		m.upsert(ev.ID, StatusRunning, 0)
		m.detailFor(ev.ID)
	case pyshim.EventStdout:
		if d := m.detailFor(ev.ID); d != nil {
			d.Stdout += ev.Data
		}
	case pyshim.EventStderr:
		if d := m.detailFor(ev.ID); d != nil {
			d.Stderr += ev.Data
		}
	case pyshim.EventTestEnd:
		status := statusFromOutcome(ev.Outcome)
		m.upsert(ev.ID, status, ev.DurationMs)
		if d := m.detailFor(ev.ID); d != nil {
			d.Status = status
			d.DurationMs = ev.DurationMs
			d.Traceback = ev.Traceback
		}
	case pyshim.EventRunEnd:
		m.state = StateCompleted
		m.counts = Counts{
			Passed:              ev.Passed,
			Failed:              ev.Failed,
			Errored:             ev.Errored,
			Skipped:             ev.Skipped,
			ExpectedFailures:    ev.ExpectedFailures,
			UnexpectedSuccesses: ev.UnexpectedSuccesses,
		}
	}
}

// upsert sets the row's status (and, when positive, duration) for id,
// appending a new row in first-seen order if id was not already known --
// this is how rows populate for a full-suite run (empty initial selection)
// and how any test not statically discovered in the tree still shows up
// live.
func (m *Model) upsert(id string, status Status, durationMs int64) {
	if id == "" {
		return
	}
	if i, ok := m.index[id]; ok {
		m.rows[i].Status = status
		if durationMs > 0 {
			m.rows[i].DurationMs = durationMs
		}
		return
	}
	m.index[id] = len(m.rows)
	m.rows = append(m.rows, Row{ID: id, Status: status, DurationMs: durationMs})
}

// detailFor returns the TestDetail record for id, lazily creating it on
// first access -- this is how stdout/stderr chunks and test_end's
// outcome/traceback accumulate onto the same record regardless of which
// event type is the first to reference id. Returns nil for an empty id
// (guards against a malformed/empty-ID event never surfacing a spurious
// detail entry).
func (m *Model) detailFor(id string) *TestDetail {
	if id == "" {
		return nil
	}
	d, ok := m.details[id]
	if !ok {
		d = &TestDetail{ID: id}
		m.details[id] = d
	}
	return d
}

// finalizeTerminalState resolves the run screen's final State once the
// events channel has closed: run_end already flips StateCompleted via
// applyEvent, so this only distinguishes StateCancelled (the user asked to
// cancel) from StateIncomplete (the process ended without run_end -- a
// crash, not a fallback case; see design: "Partial-run crash").
func (m *Model) finalizeTerminalState() {
	if m.state == StateCompleted {
		return
	}
	if m.cancelRequested {
		m.state = StateCancelled
		return
	}
	m.state = StateIncomplete
}

func statusFromOutcome(o pyshim.Outcome) Status {
	switch o {
	case pyshim.OutcomePass:
		return StatusPass
	case pyshim.OutcomeFail:
		return StatusFail
	case pyshim.OutcomeError:
		return StatusError
	case pyshim.OutcomeSkip:
		return StatusSkip
	case pyshim.OutcomeExpectedFailure:
		return StatusExpectedFailure
	case pyshim.OutcomeUnexpectedSuccess:
		return StatusUnexpectedSuccess
	default:
		return StatusRunning
	}
}

// View renders the run screen.
func (m Model) View() string {
	if m.state == StateIdle {
		return "no run yet -- press r on the Discovery screen to run the current selection\n"
	}

	var b strings.Builder
	b.WriteString(m.headerLine())
	b.WriteString("\n\n")
	for i, r := range m.rows {
		if i == m.cursor {
			b.WriteString("> ")
		} else {
			b.WriteString("  ")
		}
		b.WriteString(r.Status.glyph())
		b.WriteString(" ")
		b.WriteString(r.ID)
		b.WriteString("\n")
	}
	b.WriteString("\n")
	b.WriteString(m.footerLine())
	return b.String()
}

func (m Model) headerLine() string {
	switch m.state {
	case StateRunning:
		return fmt.Sprintf("%s running %d/%d", m.spinner.View(), m.Completed(), m.Total())
	case StateCompleted:
		return fmt.Sprintf(
			"completed: %d passed, %d failed, %d errored, %d skipped, %d expected failures, %d unexpected successes",
			m.counts.Passed, m.counts.Failed, m.counts.Errored, m.counts.Skipped, m.counts.ExpectedFailures, m.counts.UnexpectedSuccesses,
		)
	case StateCancelled:
		return "cancelled"
	case StateIncomplete:
		return "incomplete run: the process ended before run_end was received"
	default:
		return ""
	}
}

func (m Model) footerLine() string {
	switch {
	case m.state == StateRunning:
		return "press c to cancel\n"
	case m.state.IsTerminal():
		return "press enter to inspect a test, f to rerun failed\n"
	default:
		return ""
	}
}
