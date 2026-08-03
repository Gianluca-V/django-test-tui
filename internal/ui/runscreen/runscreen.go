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
	"github.com/charmbracelet/bubbles/progress"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/pyshim"
	"github.com/gianluca-v/django-test-tui/internal/ui/theme"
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

	// offset/height window the visible slice of view items so a run with far
	// more tests than fit on screen scrolls instead of overflowing the panel
	// -- mirrors internal/ui/tree's own O(visible) windowing. width is
	// retained for future truncation; both are set from the root model's
	// tea.WindowSizeMsg via SetSize.
	offset int
	width  int
	height int

	// grouped toggles rendering the results grouped under collapsible
	// per-app headers (key: 'g'); collapsed tracks which app groups are
	// folded (key: space on a header). view is the flattened, currently-
	// renderable item list (plain rows in flat mode; headers + expanded rows
	// in grouped mode) the cursor indexes into -- rebuilt whenever rows,
	// grouping, or collapse state change.
	grouped   bool
	collapsed map[string]bool
	view      []viewItem

	// details accumulates per-test capture (TestDetail) alongside rows, as
	// the same events fold in -- the internal/ui/verbose detail pane reads
	// this via Detail(id). Keyed by the same dotted-path id as rows/index.
	details map[string]*TestDetail

	seededTotal int
	total       int

	state           State
	cancelRequested bool
	counts          Counts

	spinner  spinner.Model
	progress progress.Model

	// parallelNotice renders a one-line heads-up that this run executes under
	// Django's --parallel, where per-test timing and per-test captured
	// stdout/stderr are unavailable by design (see WithParallelNotice).
	parallelNotice bool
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
		progress:    progress.New(progress.WithDefaultGradient(), progress.WithoutPercentage()),
		collapsed:   make(map[string]bool),
	}
	for _, id := range selection {
		m.index[id] = len(m.rows)
		m.rows = append(m.rows, Row{ID: id, Status: StatusPending})
	}
	m.rebuildView()
	return m
}

// WithParallelNotice marks this run as executing under Django's `--parallel`,
// in which per-test timing (duration_ms arrives as 0 -- the parent process
// replays each worker's startTest/stopTest back-to-back) and per-test captured
// stdout/stderr (workers write into the shared pipe untagged) are unavailable;
// only outcomes, failure tracebacks, and the total are meaningful. When set,
// View renders a one-line heads-up so the absent per-test durations read as an
// expected tradeoff rather than a bug. Chained after New at the run's start.
func (m Model) WithParallelNotice(active bool) Model {
	m.parallelNotice = active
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

// EffectiveCounts returns the authoritative run_end aggregate once a run has
// Completed, or a best-effort tally derived from the per-test rows for a
// Cancelled/Incomplete run (whose run_end never arrived). This is what run
// history records, so a partial run still stores accurate pass/fail numbers
// alongside its per-test results (spec change: history covers every terminal
// run, not only completed ones).
func (m Model) EffectiveCounts() Counts {
	if m.state == StateCompleted {
		return m.counts
	}
	var c Counts
	for _, r := range m.rows {
		switch r.Status {
		case StatusPass:
			c.Passed++
		case StatusFail:
			c.Failed++
		case StatusError:
			c.Errored++
		case StatusSkip:
			c.Skipped++
		case StatusExpectedFailure:
			c.ExpectedFailures++
		case StatusUnexpectedSuccess:
			c.UnexpectedSuccesses++
		}
	}
	return c
}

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

// viewItem is one renderable line: either a per-app group header (grouped
// mode) or a reference to a row by index (rowIdx). The cursor indexes the
// view slice, so both modes share one navigation/windowing code path.
type viewItem struct {
	header bool
	app    string // set when header
	rowIdx int    // valid when !header
}

// appOf derives a row's "app" group key from its dotted/pytest id: the first
// path segment (e.g. "users" from "users.tests.UsersTest.test_login", or
// "test_sample.py" from "test_sample.py::test_bare"). Falls back to the whole
// id when it has no separator.
func appOf(id string) string {
	if i := strings.IndexAny(id, ".:"); i > 0 {
		return id[:i]
	}
	return id
}

// rebuildView recomputes the flattened view item list from rows + grouping/
// collapse state. Flat mode is a 1:1 row list (so every existing flat-mode
// caller and test sees identical cursor/selection behavior); grouped mode
// emits a header per app (in first-seen order) followed by that app's rows
// unless the app is collapsed.
func (m *Model) rebuildView() {
	m.view = m.view[:0]
	if !m.grouped {
		for i := range m.rows {
			m.view = append(m.view, viewItem{rowIdx: i})
		}
		m.clampCursor()
		return
	}

	order := make([]string, 0)
	seen := make(map[string]bool)
	for _, r := range m.rows {
		a := appOf(r.ID)
		if !seen[a] {
			seen[a] = true
			order = append(order, a)
		}
	}
	for _, a := range order {
		m.view = append(m.view, viewItem{header: true, app: a})
		if m.collapsed[a] {
			continue
		}
		for i, r := range m.rows {
			if appOf(r.ID) == a {
				m.view = append(m.view, viewItem{rowIdx: i})
			}
		}
	}
	m.clampCursor()
}

// clampCursor keeps the cursor within the current view bounds.
func (m *Model) clampCursor() {
	if m.cursor >= len(m.view) {
		m.cursor = len(m.view) - 1
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
}

// SelectedID returns the id of the row currently under the cursor, or "" if
// the cursor is on a group header or there are no rows.
func (m Model) SelectedID() string {
	if m.cursor < 0 || m.cursor >= len(m.view) {
		return ""
	}
	it := m.view[m.cursor]
	if it.header {
		return ""
	}
	return m.rows[it.rowIdx].ID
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
		// New rows may have appeared (upsert) -- refresh the view so grouping
		// and the cursor/window stay consistent.
		m.rebuildView()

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
			if m.cursor < len(m.view)-1 {
				m.cursor++
			}
		case msg.String() == "g":
			// Toggle grouping results under collapsible per-app headers.
			m.grouped = !m.grouped
			m.cursor = 0
			m.offset = 0
			m.rebuildView()
		case msg.String() == " ":
			// Fold/unfold the app group under the cursor (grouped mode only).
			if m.grouped && m.cursor >= 0 && m.cursor < len(m.view) && m.view[m.cursor].header {
				app := m.view[m.cursor].app
				m.collapsed[app] = !m.collapsed[app]
				m.rebuildView()
			}
		}
		m.clampOffset()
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

// SetSize records the run screen's visible content window (from the root
// model's tea.WindowSizeMsg) and re-clamps the scroll offset so the cursor
// stays in view. rowsHeight reserves the header line (+ its blank line) and
// the footer line (+ its blank line) that View renders around the row list.
func (m Model) SetSize(width, height int) Model {
	m.width = width
	m.height = height
	// Size the overall progress bar to the panel width (bounded so it never
	// overflows a narrow right panel or degenerates on a tiny one).
	barWidth := width
	if barWidth > 60 {
		barWidth = 60
	}
	if barWidth < 10 {
		barWidth = 10
	}
	m.progress.Width = barWidth
	m.clampOffset()
	return m
}

// rowsHeight is how many test rows fit in the current window, after
// reserving the 4 chrome lines View draws around them (header + blank,
// blank + footer). Falls back to a sane default before the first size
// arrives so a size-less unit test still renders every row.
func (m Model) rowsHeight() int {
	if m.height <= 0 {
		return len(m.view)
	}
	// Reserve the 4 chrome lines View always draws (header + blank, blank +
	// footer), plus one more for the parallel-mode notice line when shown.
	chrome := 4
	if m.parallelNotice {
		chrome++
	}
	h := m.height - chrome
	if h < 1 {
		return 1
	}
	return h
}

// clampOffset keeps the scroll window containing the cursor and within the
// row-list bounds -- mirrors internal/ui/tree.clampOffset.
func (m *Model) clampOffset() {
	h := m.rowsHeight()
	if h <= 0 {
		m.offset = 0
		return
	}
	if m.cursor < m.offset {
		m.offset = m.cursor
	}
	if m.cursor >= m.offset+h {
		m.offset = m.cursor - h + 1
	}
	maxOffset := len(m.view) - h
	if maxOffset < 0 {
		maxOffset = 0
	}
	if m.offset > maxOffset {
		m.offset = maxOffset
	}
	if m.offset < 0 {
		m.offset = 0
	}
}

// View renders the run screen.
func (m Model) View() string {
	if m.state == StateIdle {
		return "no run yet -- press r on the Discovery screen to run the current selection\n"
	}

	var b strings.Builder
	b.WriteString(m.headerLine())
	b.WriteString("\n")
	if bar := m.progressBar(); bar != "" {
		b.WriteString(bar)
		b.WriteString("\n")
	}
	if m.parallelNotice {
		b.WriteString(theme.Muted("⚡ parallel mode: per-test timing & captured output are limited"))
		b.WriteString("\n")
	}
	b.WriteString("\n")

	// Window the view items: only [offset, offset+rowsHeight) render, so a
	// run with more tests than fit on screen scrolls instead of overflowing.
	h := m.rowsHeight()
	start := m.offset
	end := start + h
	if end > len(m.view) {
		end = len(m.view)
	}
	if start > end {
		start = end
	}
	for i := start; i < end; i++ {
		it := m.view[i]
		if i == m.cursor {
			b.WriteString(theme.Cursor("> "))
		} else {
			b.WriteString("  ")
		}
		if it.header {
			arrow := "▼ "
			if m.collapsed[it.app] {
				arrow = "▶ "
			}
			b.WriteString(theme.Muted(arrow))
			b.WriteString(theme.Text(it.app))
			b.WriteString(theme.Muted(m.appSummary(it.app)))
			b.WriteString("\n")
			continue
		}
		r := m.rows[it.rowIdx]
		if m.grouped {
			b.WriteString("  ") // indent rows under their app header
		}
		b.WriteString(colorGlyph(r.Status))
		b.WriteString(" ")
		b.WriteString(r.ID)
		// Per-test duration, dimmed and trailing so the glyph+id prefix that
		// the rest of the app keys on stays byte-stable (only terminal rows
		// have a meaningful duration; pending/running render none).
		if d := formatDuration(r.DurationMs); d != "" {
			b.WriteString("  ")
			b.WriteString(theme.Muted(d))
		}
		b.WriteString("\n")
	}

	b.WriteString("\n")
	b.WriteString(m.footerLine())
	return b.String()
}

// appSummary renders a compact " (done/total)" count for an app group
// header.
func (m Model) appSummary(app string) string {
	total, done := 0, 0
	for _, r := range m.rows {
		if appOf(r.ID) != app {
			continue
		}
		total++
		if r.Status.isTerminal() {
			done++
		}
	}
	return fmt.Sprintf("  (%d/%d)", done, total)
}

// progressBar renders the overall completion bar (bubbles/progress) once the
// suite total is known, or "" before then (so an empty/idle run draws no bar).
func (m Model) progressBar() string {
	total := m.Total()
	if total <= 0 {
		return ""
	}
	ratio := float64(m.Completed()) / float64(total)
	if ratio > 1 {
		ratio = 1
	}
	return m.progress.ViewAs(ratio)
}

// totalTestMs sums every row's recorded duration -- the aggregate test
// execution time shown in the header (distinct from wall-clock, which the
// root model tracks for run history; this is the sum the user watches climb).
func (m Model) totalTestMs() int64 {
	var sum int64
	for _, r := range m.rows {
		sum += r.DurationMs
	}
	return sum
}

// formatDuration renders a millisecond duration compactly ("12ms", "1.4s"),
// or "" for a non-positive (unrecorded) duration.
func formatDuration(ms int64) string {
	if ms <= 0 {
		return ""
	}
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	return fmt.Sprintf("%.1fs", float64(ms)/1000)
}

// colorGlyph renders a status's bracketed glyph in its status color, so the
// run list reads at a glance (green pass, red fail/error, amber skip/xfail,
// cyan running).
func colorGlyph(s Status) string {
	g := s.glyph()
	switch s {
	case StatusPass:
		return theme.Pass(g)
	case StatusFail, StatusError:
		return theme.Fail(g)
	case StatusSkip, StatusExpectedFailure:
		return theme.Skip(g)
	case StatusRunning:
		return theme.Running(g)
	case StatusUnexpectedSuccess:
		return theme.Fail(g)
	default:
		return theme.Muted(g)
	}
}

func (m Model) headerLine() string {
	switch m.state {
	case StateRunning:
		if m.cancelRequested {
			// Between the keypress and the process actually dying there is
			// real work: a process-tree kill, and (with a compose profile)
			// a container teardown. Saying "running" through that window
			// makes a working cancel look inert.
			return fmt.Sprintf("%s cancelling…%s", m.spinner.View(), m.totalTimeSuffix())
		}
		return fmt.Sprintf("%s running %d/%d%s", m.spinner.View(), m.Completed(), m.Total(), m.totalTimeSuffix())
	case StateCompleted:
		return fmt.Sprintf(
			"completed: %d passed, %d failed, %d errored, %d skipped, %d expected failures, %d unexpected successes%s",
			m.counts.Passed, m.counts.Failed, m.counts.Errored, m.counts.Skipped, m.counts.ExpectedFailures, m.counts.UnexpectedSuccesses, m.totalTimeSuffix(),
		)
	case StateCancelled:
		return "cancelled" + m.totalTimeSuffix()
	case StateIncomplete:
		return "incomplete run: the process ended before run_end was received" + m.totalTimeSuffix()
	default:
		return ""
	}
}

// totalTimeSuffix renders the trailing aggregate test-time note (" · 1.4s
// total"), or "" when nothing has been timed yet -- appended so the leading
// "running .../"completed:" text the e2e tests key on stays a stable prefix.
func (m Model) totalTimeSuffix() string {
	if d := formatDuration(m.totalTestMs()); d != "" {
		return "  ·  " + d + " total"
	}
	return ""
}

func (m Model) footerLine() string {
	switch {
	case m.state == StateRunning && m.cancelRequested:
		return "stopping the run and tearing the environment down…\n"
	case m.state == StateRunning:
		return "press c to cancel\n"
	case m.state.IsTerminal():
		return "press enter to inspect a test, shift+r to rerun this test, f to rerun failed, g to group by app\n"
	default:
		return ""
	}
}
