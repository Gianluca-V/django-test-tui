// Package coverage implements the Coverage panel sub-model: it renders the
// line-coverage report parsed from a coverage-enabled run (overall percentage
// plus a scrollable, sortable per-file breakdown). Like runscreen and tree it
// owns only UI state and defines its own leaf data types, so it never imports
// the root internal/ui package (which imports it) -- the root model converts
// its ui.CoverageReport transport DTO into this package's Report when feeding
// it in via SetReport.
package coverage

import (
	"fmt"
	"sort"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/ui/theme"
)

// FileRow is one measured file's coverage summary.
type FileRow struct {
	Path         string
	Percent      float64
	Statements   int
	MissingLines int
}

// Report is the parsed, project-scoped coverage result fed into the panel.
// Ready is false until the first report arrives (a coverage run is still in
// flight, or coverage is off); Err, when set, is shown instead of numbers.
type Report struct {
	TotalPercent float64
	Files        []FileRow
	Err          error
	Ready        bool
}

// sortMode selects the per-file ordering.
type sortMode int

const (
	sortWorst sortMode = iota // lowest coverage first (the actionable default)
	sortPath                  // alphabetical by path
)

// KeyMap is the panel's own key bindings.
type KeyMap struct {
	Up   key.Binding
	Down key.Binding
	Sort key.Binding
}

// DefaultKeyMap returns the panel's default key bindings.
func DefaultKeyMap() KeyMap {
	return KeyMap{
		Up:   key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑/k", "up")),
		Down: key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓/j", "down")),
		Sort: key.NewBinding(key.WithKeys("s"), key.WithHelp("s", "sort")),
	}
}

// Model is the Coverage panel's Bubble Tea sub-model.
type Model struct {
	keys   KeyMap
	report Report
	sort   sortMode

	cursor int
	offset int
	width  int
	height int
}

// New returns an empty Coverage panel (no report yet).
func New() Model { return Model{keys: DefaultKeyMap()} }

// SetReport feeds a freshly-parsed report into the panel, re-sorting per the
// current mode and re-clamping the scroll window. Marks the report Ready.
func (m Model) SetReport(r Report) Model {
	r.Ready = true
	m.report = r
	m.cursor = 0
	m.offset = 0
	m.applySort()
	return m
}

// Ready reports whether a coverage report has been received.
func (m Model) Ready() bool { return m.report.Ready }

// SetSize records the panel's visible content window.
func (m Model) SetSize(width, height int) Model {
	m.width, m.height = width, height
	m.clampOffset()
	return m
}

// Update handles navigation and sort-mode cycling.
func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	keyMsg, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}
	switch {
	case key.Matches(keyMsg, m.keys.Up):
		if m.cursor > 0 {
			m.cursor--
		}
	case key.Matches(keyMsg, m.keys.Down):
		if m.cursor < len(m.report.Files)-1 {
			m.cursor++
		}
	case key.Matches(keyMsg, m.keys.Sort):
		if m.sort == sortWorst {
			m.sort = sortPath
		} else {
			m.sort = sortWorst
		}
		m.cursor = 0
		m.offset = 0
		m.applySort()
	}
	m.clampOffset()
	return m, nil
}

func (m *Model) applySort() {
	files := m.report.Files
	sort.Slice(files, func(i, j int) bool {
		if m.sort == sortPath {
			return files[i].Path < files[j].Path
		}
		if files[i].Percent != files[j].Percent {
			return files[i].Percent < files[j].Percent
		}
		return files[i].Path < files[j].Path
	})
}

// rowsHeight is how many file rows fit after the header/footer chrome.
func (m Model) rowsHeight() int {
	if m.height <= 0 {
		return len(m.report.Files)
	}
	h := m.height - 4
	if h < 1 {
		return 1
	}
	return h
}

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
	maxOffset := len(m.report.Files) - h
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

// View renders the Coverage panel.
func (m Model) View() string {
	if !m.report.Ready {
		return theme.Muted("no coverage yet -- enable coverage and run the suite\n")
	}
	if m.report.Err != nil {
		return theme.Fail("coverage unavailable: ") + m.report.Err.Error() +
			theme.Muted("\n(is the `coverage` package installed in the project's environment?)\n")
	}

	var b strings.Builder
	b.WriteString(theme.Text(fmt.Sprintf("Total coverage: %s", colorPercent(m.report.TotalPercent))))
	b.WriteString(theme.Muted(fmt.Sprintf("   (%d files)", len(m.report.Files))))
	b.WriteString("\n\n")

	h := m.rowsHeight()
	start := m.offset
	end := start + h
	if end > len(m.report.Files) {
		end = len(m.report.Files)
	}
	if start > end {
		start = end
	}
	for i := start; i < end; i++ {
		f := m.report.Files[i]
		if i == m.cursor {
			b.WriteString(theme.Cursor("> "))
		} else {
			b.WriteString("  ")
		}
		b.WriteString(colorPercent(f.Percent))
		b.WriteString("  ")
		b.WriteString(theme.Text(f.Path))
		if f.MissingLines > 0 {
			b.WriteString(theme.Muted(fmt.Sprintf("  (%d uncovered)", f.MissingLines)))
		}
		b.WriteString("\n")
	}

	b.WriteString("\n")
	b.WriteString(theme.Muted(m.footer()))
	return b.String()
}

func (m Model) footer() string {
	which := "worst first"
	if m.sort == sortPath {
		which = "by path"
	}
	return fmt.Sprintf("↑/↓ move · s sort (%s)", which)
}

// colorPercent renders a coverage percentage right-padded to a stable width and
// colored by threshold: green >= 80, amber >= 50, red below.
func colorPercent(p float64) string {
	s := fmt.Sprintf("%5.1f%%", p)
	switch {
	case p >= 80:
		return theme.Pass(s)
	case p >= 50:
		return theme.Skip(s)
	default:
		return theme.Fail(s)
	}
}
