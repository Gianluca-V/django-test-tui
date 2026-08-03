package coverage

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func contains(s, sub string) bool { return strings.Contains(s, sub) }

// TestView_EmptyBeforeReport proves the panel shows a helpful placeholder until
// a report arrives, rather than a blank or misleading 0%.
func TestView_EmptyBeforeReport(t *testing.T) {
	if got := New().View(); !contains(got, "no coverage yet") {
		t.Errorf("empty panel view = %q, want a 'no coverage yet' placeholder", got)
	}
}

// TestView_ShowsTotalAndFilesWorstFirst proves a set report renders the total
// percentage and the per-file rows ordered worst-covered first by default.
func TestView_ShowsTotalAndFilesWorstFirst(t *testing.T) {
	m := New().SetSize(80, 20).SetReport(Report{
		TotalPercent: 62.5,
		Files: []FileRow{
			{Path: "appa/tests.py", Percent: 100, Statements: 2},
			{Path: "appa/logic.py", Percent: 50, Statements: 6, MissingLines: 3},
		},
	})
	view := m.View()
	if !contains(view, "62.5%") {
		t.Errorf("view missing total 62.5%%; got:\n%s", view)
	}
	// Worst-first: logic.py (50%) must appear before tests.py (100%).
	li, ti := strings.Index(view, "appa/logic.py"), strings.Index(view, "appa/tests.py")
	if li < 0 || ti < 0 || li > ti {
		t.Errorf("files not ordered worst-first (logic=%d tests=%d); got:\n%s", li, ti, view)
	}
	if !contains(view, "3 uncovered") {
		t.Errorf("view missing uncovered-line count; got:\n%s", view)
	}
}

// TestSortToggle_SwitchesToPathOrder proves pressing 's' cycles to
// alphabetical-by-path ordering.
func TestSortToggle_SwitchesToPathOrder(t *testing.T) {
	m := New().SetSize(80, 20).SetReport(Report{
		Files: []FileRow{
			{Path: "zzz.py", Percent: 10, Statements: 1},
			{Path: "aaa.py", Percent: 90, Statements: 1},
		},
	})
	// Default worst-first: zzz (10%) before aaa (90%).
	if v := m.View(); strings.Index(v, "zzz.py") > strings.Index(v, "aaa.py") {
		t.Fatalf("default order not worst-first; got:\n%s", v)
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	// Now by path: aaa before zzz.
	if v := m.View(); strings.Index(v, "aaa.py") > strings.Index(v, "zzz.py") {
		t.Errorf("after 's' not ordered by path; got:\n%s", v)
	}
}

// TestView_ShowsErrorReason proves a failed measurement surfaces the reason
// (e.g. coverage not installed) instead of numbers or a crash.
func TestView_ShowsErrorReason(t *testing.T) {
	m := New().SetReport(Report{Err: errors.New("No module named coverage")})
	if got := m.View(); !contains(got, "coverage unavailable") || !contains(got, "No module named coverage") {
		t.Errorf("view = %q, want it to surface the error reason", got)
	}
}
