// Package verbose implements the verbose detail pane sub-model: a
// scrollable, searchable view of one test's full captured detail (outcome,
// duration, traceback, and reassembled stdout/stderr -- captured even for a
// PASSING test, per the design's "verbose-output" capability). It is
// opened from the run screen (Enter on a selected row) and routed by the
// root ui.Model the same way runscreen already is.
package verbose

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/ui/runscreen"
)

// KeyMap is the verbose screen's own key bindings.
type KeyMap struct {
	StartSearch   key.Binding
	ConfirmSearch key.Binding
	CancelSearch  key.Binding
	NextMatch     key.Binding
	PrevMatch     key.Binding
}

// DefaultKeyMap returns the verbose screen's default key bindings.
func DefaultKeyMap() KeyMap {
	return KeyMap{
		StartSearch:   key.NewBinding(key.WithKeys("/"), key.WithHelp("/", "search")),
		ConfirmSearch: key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "confirm search")),
		CancelSearch:  key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "cancel search")),
		NextMatch:     key.NewBinding(key.WithKeys("n"), key.WithHelp("n", "next match")),
		PrevMatch:     key.NewBinding(key.WithKeys("N"), key.WithHelp("N", "prev match")),
	}
}

// Model is the verbose detail pane's Bubble Tea sub-model. The zero value
// is inactive ("no test selected") and safe to render/Update -- the same
// convention runscreen.Model uses for its StateIdle zero value.
//
// The detail is snapshotted at New() time from runscreen.Model.Detail
// rather than kept live -- opening the pane captures a point-in-time view;
// re-opening (pressing enter again) picks up whatever has accumulated
// since. Live-updating the open pane while more output streams in is out
// of this slice's scope (verbose-output's spec scenario only requires
// captured output to be visible and searchable once opened).
type Model struct {
	active bool
	detail runscreen.TestDetail

	lines    []string
	viewport viewport.Model
	keys     KeyMap

	search    textinput.Model
	searching bool
	query     string
	matches   []int
	matchIdx  int
}

// New builds a verbose detail pane for detail (see
// runscreen.Model.Detail).
func New(detail runscreen.TestDetail) Model {
	content := renderDetail(detail)
	vp := viewport.New(80, 20)
	vp.SetContent(content)

	ti := textinput.New()
	ti.Prompt = "/"
	ti.Placeholder = "search..."

	return Model{
		active:   true,
		detail:   detail,
		lines:    strings.Split(content, "\n"),
		viewport: vp,
		keys:     DefaultKeyMap(),
		search:   ti,
	}
}

// SetSize resizes the underlying viewport -- called from the root model's
// tea.WindowSizeMsg handling, mirroring tree.Model.SetHeight. Safe to call
// on an inactive (zero-value) Model.
func (m Model) SetSize(width, height int) Model {
	m.viewport.Width = width
	m.viewport.Height = height
	return m
}

// Searching reports whether the search input is currently focused. The
// root model uses this to decide whether an Esc keypress should cancel the
// in-progress search (handled here, by falling through to Update) or
// navigate back to the Run screen (handled by the root model itself).
func (m Model) Searching() bool { return m.searching }

// PlainText returns the open test's detail as unstyled text (id, traceback,
// and captured stdout/stderr), for copying to the system clipboard. It is
// reconstructed from the raw TestDetail rather than the rendered viewport
// content so it never carries lipgloss ANSI styling.
func (m Model) PlainText() string {
	var b strings.Builder
	b.WriteString(m.detail.ID)
	b.WriteString("\n")
	if m.detail.Traceback != "" {
		b.WriteString("\n")
		b.WriteString(m.detail.Traceback)
		b.WriteString("\n")
	}
	if m.detail.Stdout != "" {
		b.WriteString("\n--- stdout ---\n")
		b.WriteString(m.detail.Stdout)
		b.WriteString("\n")
	}
	if m.detail.Stderr != "" {
		b.WriteString("\n--- stderr ---\n")
		b.WriteString(m.detail.Stderr)
		b.WriteString("\n")
	}
	return b.String()
}

// Update satisfies the sub-model Update contract used by the root ui.Model.
func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	if !m.active {
		return m, nil
	}

	if keyMsg, ok := msg.(tea.KeyMsg); ok {
		if m.searching {
			return m.updateSearching(keyMsg)
		}

		switch {
		case key.Matches(keyMsg, m.keys.StartSearch):
			m.searching = true
			m.search.Focus()
			return m, textinput.Blink
		case len(m.matches) > 0 && key.Matches(keyMsg, m.keys.NextMatch):
			m.jumpToMatch((m.matchIdx + 1) % len(m.matches))
			return m, nil
		case len(m.matches) > 0 && key.Matches(keyMsg, m.keys.PrevMatch):
			m.jumpToMatch((m.matchIdx - 1 + len(m.matches)) % len(m.matches))
			return m, nil
		}
	}

	var cmd tea.Cmd
	m.viewport, cmd = m.viewport.Update(msg)
	return m, cmd
}

// updateSearching handles key input while the search box is focused:
// typing feeds the textinput, Enter confirms the query (computing matches
// and jumping to the first one), Esc discards it.
func (m Model) updateSearching(msg tea.KeyMsg) (Model, tea.Cmd) {
	switch {
	case key.Matches(msg, m.keys.ConfirmSearch):
		m.searching = false
		m.query = m.search.Value()
		m.search.Blur()
		m.computeMatches()
		if len(m.matches) > 0 {
			m.jumpToMatch(0)
		}
		return m, nil
	case key.Matches(msg, m.keys.CancelSearch):
		m.searching = false
		m.search.SetValue("")
		m.search.Blur()
		return m, nil
	}

	var cmd tea.Cmd
	m.search, cmd = m.search.Update(msg)
	return m, cmd
}

// computeMatches rebuilds the set of content-line indices containing
// m.query (case-insensitive substring match) -- this is what makes the
// pane searchable, not just scrollable (spec: verbose-output, "scrollable
// and searchable").
func (m *Model) computeMatches() {
	m.matches = nil
	m.matchIdx = 0
	if m.query == "" {
		return
	}
	needle := strings.ToLower(m.query)
	for i, line := range m.lines {
		if strings.Contains(strings.ToLower(line), needle) {
			m.matches = append(m.matches, i)
		}
	}
}

// jumpToMatch scrolls the viewport so matches[idx] is visible.
func (m *Model) jumpToMatch(idx int) {
	if idx < 0 || idx >= len(m.matches) {
		return
	}
	m.matchIdx = idx
	m.viewport.SetYOffset(m.matches[idx])
}

// View renders the verbose detail pane.
func (m Model) View() string {
	if !m.active {
		return "no test selected -- press enter on a Run screen row to inspect it\n"
	}

	var b strings.Builder
	b.WriteString(m.viewport.View())
	b.WriteString("\n")
	b.WriteString(m.footerLine())
	return b.String()
}

func (m Model) footerLine() string {
	if m.searching {
		return m.search.View()
	}
	if m.query != "" {
		if len(m.matches) == 0 {
			return fmt.Sprintf("search: %q -- no matches (/ to search again, esc to go back)", m.query)
		}
		return fmt.Sprintf("search: %q -- match %d/%d (n/N to cycle, esc to go back)", m.query, m.matchIdx+1, len(m.matches))
	}
	return "/ to search, esc to go back"
}

// renderDetail assembles the full detail content: header line
// (id/outcome/duration), traceback (if any), then stdout/stderr -- present
// even when empty, so "not suppressed on PASS" is visibly true rather than
// an absent section that looks like a bug.
func renderDetail(d runscreen.TestDetail) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s -- %s (%dms)\n\n", d.ID, d.Status.Label(), d.DurationMs)

	if d.Traceback != "" {
		b.WriteString("--- traceback ---\n")
		writeBlock(&b, d.Traceback)
		b.WriteString("\n")
	}

	b.WriteString("--- stdout ---\n")
	writeBlock(&b, d.Stdout)
	b.WriteString("\n--- stderr ---\n")
	writeBlock(&b, d.Stderr)

	return b.String()
}

func writeBlock(b *strings.Builder, s string) {
	if s == "" {
		b.WriteString("(empty)\n")
		return
	}
	b.WriteString(s)
	if !strings.HasSuffix(s, "\n") {
		b.WriteString("\n")
	}
}
