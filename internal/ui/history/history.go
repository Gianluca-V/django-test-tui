// Package history implements the run-history screen sub-model: a
// bubbles/list of past runs (newest first, as returned by
// persistence.Store.ListRuns) with an empty-state message when no runs
// have been persisted yet, and a detail sub-view showing one run's
// per-test breakdown once opened (spec: run-history, "History survives
// restart"). It is routed by the root ui.Model the same way tree and
// runscreen already are (see design: "Screen/navigation").
//
// This package never touches persistence.Store directly -- loading is
// root-level orchestration (see internal/ui's loadHistoryCmd/
// loadHistoryDetailCmd), since dispatching a tea.Cmd against the injected
// Store requires the reference the root model holds, per the design's
// "UI depends on interfaces, not concretes" rule. Model only renders
// already-loaded data and reports navigation state back up (SelectedRunID).
package history

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/list"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/persistence"
)

// phase tracks whether the screen is showing the run list or one run's
// detail breakdown.
type phase int

const (
	phaseList phase = iota
	phaseDetail
)

// runItem adapts a persistence.RunSummary into a bubbles/list.Item.
type runItem struct {
	summary persistence.RunSummary
}

func (i runItem) Title() string {
	return i.summary.StartedAt.Local().Format("2006-01-02 15:04:05")
}

func (i runItem) Description() string {
	s := i.summary
	return fmt.Sprintf(
		"pass %d  fail %d  error %d  skip %d  xfail %d  xpass %d  (%dms)",
		s.Passed, s.Failed, s.Errored, s.Skipped, s.ExpectedFailures, s.UnexpectedSuccesses, s.DurationMs,
	)
}

func (i runItem) FilterValue() string { return i.Title() }

// Model is the history screen's Bubble Tea sub-model.
type Model struct {
	list     list.Model
	viewport viewport.Model
	phase    phase

	loaded  bool
	loadErr error

	detailErr error
}

// defaultWidth/defaultHeight give the list and viewport a sane size before
// the first real tea.WindowSizeMsg arrives -- matches verbose.New's own
// default (see internal/ui/verbose), so both render real content
// immediately instead of a degenerate zero-size view.
const (
	defaultWidth  = 80
	defaultHeight = 20
)

// New returns an empty history screen, before any run list has ever been
// loaded (View shows a loading state until the first SetRuns call).
func New() Model {
	l := list.New(nil, list.NewDefaultDelegate(), defaultWidth, defaultHeight)
	l.Title = "Run History"
	l.SetShowStatusBar(false)
	l.SetShowHelp(false)
	l.SetFilteringEnabled(false)
	return Model{list: l, viewport: viewport.New(defaultWidth, defaultHeight)}
}

// SetSize resizes both the run list and the detail viewport -- called
// from the root model's tea.WindowSizeMsg handler, mirroring
// verbose.Model.SetSize.
func (m Model) SetSize(width, height int) Model {
	m.list.SetSize(width, height)
	m.viewport.Width = width
	m.viewport.Height = height
	return m
}

// SetRuns installs a freshly loaded run list (see persistence.Store.
// ListRuns's newest-first contract -- this Model renders whatever order
// it is given, it does not re-sort), or an error if loading failed,
// surfaced instead of crashing (mirrors the discovery screen's actionable
// error state). Called by the root model when historyLoadedMsg arrives.
func (m Model) SetRuns(runs []persistence.RunSummary, err error) Model {
	m.loaded = true
	m.loadErr = err
	if err != nil {
		return m
	}
	items := make([]list.Item, len(runs))
	for i, r := range runs {
		items[i] = runItem{summary: r}
	}
	m.list.SetItems(items)
	return m
}

// SelectedRunID returns the id of the run currently highlighted in the
// list, or ok=false if there is nothing to select -- an empty/unloaded
// list, or the detail phase is currently showing (guards against a stray
// "open detail" key re-triggering a load while a detail is already open).
func (m Model) SelectedRunID() (int64, bool) {
	if m.phase != phaseList {
		return 0, false
	}
	item, ok := m.list.SelectedItem().(runItem)
	if !ok {
		return 0, false
	}
	return item.summary.ID, true
}

// ShowingDetail reports whether the detail sub-view (a past run's
// per-test breakdown) is currently open.
func (m Model) ShowingDetail() bool { return m.phase == phaseDetail }

// SetDetail installs a loaded run's detail and switches to the detail
// phase -- or surfaces a load error / not-found state instead of
// crashing. Called by the root model when historyDetailLoadedMsg arrives.
func (m Model) SetDetail(detail persistence.RunDetail, ok bool, err error) Model {
	m.phase = phaseDetail
	m.detailErr = err
	switch {
	case err != nil:
		m.viewport.SetContent(fmt.Sprintf("could not load run detail: %v", err))
	case !ok:
		m.viewport.SetContent("run not found (it may have been deleted)")
	default:
		m.viewport.SetContent(renderDetail(detail))
	}
	m.viewport.GotoTop()
	return m
}

// CloseDetail returns to the list phase. The underlying list.Model (and
// its cursor position) is untouched, so re-opening a different run's
// detail and coming back preserves where the user was browsing.
func (m Model) CloseDetail() Model {
	m.phase = phaseList
	m.detailErr = nil
	return m
}

func renderDetail(d persistence.RunDetail) string {
	var b strings.Builder
	fmt.Fprintf(&b, "run #%d -- %s\n", d.ID, d.StartedAt.Local().Format("2006-01-02 15:04:05"))
	if len(d.Selection) > 0 {
		fmt.Fprintf(&b, "selection: %s\n", strings.Join(d.Selection, ", "))
	} else {
		b.WriteString("selection: (full suite)\n")
	}
	fmt.Fprintf(&b, "duration: %dms\n\n", d.DurationMs)
	fmt.Fprintf(
		&b, "pass %d  fail %d  error %d  skip %d  xfail %d  xpass %d\n\n",
		d.Passed, d.Failed, d.Errored, d.Skipped, d.ExpectedFailures, d.UnexpectedSuccesses,
	)
	for _, tr := range d.TestResults {
		fmt.Fprintf(&b, "[%s] %s (%dms)\n", tr.Outcome, tr.NodeID, tr.DurationMs)
		if tr.Traceback != "" {
			fmt.Fprintf(&b, "%s\n", tr.Traceback)
		}
	}
	return b.String()
}

// Update satisfies the sub-model Update contract used by the root
// ui.Model. Only in-screen navigation is handled here -- list movement in
// the list phase, viewport scrolling in the detail phase. Opening/closing
// the detail phase is root-level orchestration (see internal/ui's
// OpenDetail/Back routing) because it requires dispatching a tea.Cmd
// against the injected persistence.Store, which this sub-model has no
// reference to.
func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	var cmd tea.Cmd
	switch m.phase {
	case phaseList:
		m.list, cmd = m.list.Update(msg)
	case phaseDetail:
		m.viewport, cmd = m.viewport.Update(msg)
	}
	return m, cmd
}

// View renders the history screen.
func (m Model) View() string {
	switch {
	case m.phase == phaseDetail:
		return m.viewport.View()
	case !m.loaded:
		return "loading history...\n"
	case m.loadErr != nil:
		return fmt.Sprintf("could not load history: %v\n", m.loadErr)
	case len(m.list.Items()) == 0:
		return "no runs yet -- completed runs will appear here\n"
	default:
		return m.list.View()
	}
}
