package verbose

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/ui/runscreen"
)

func passingDetail() runscreen.TestDetail {
	return runscreen.TestDetail{
		ID:         "app.tests.A.test_pass",
		Status:     runscreen.StatusPass,
		DurationMs: 12,
		Stdout:     "line one\nline two\nline three\n",
	}
}

func failingDetail() runscreen.TestDetail {
	return runscreen.TestDetail{
		ID:         "app.tests.A.test_fail",
		Status:     runscreen.StatusFail,
		DurationMs: 3,
		Traceback:  "Traceback (most recent call last):\nAssertionError: boom",
		Stdout:     "setup done\n",
		Stderr:     "warn: something\n",
	}
}

// TestNew_PassingTest_ShowsCapturedStdout is the spec scenario "Inspect a
// passing test": captured stdout for a PASSING test must be visible, not
// suppressed (spec: verbose-output).
func TestNew_PassingTest_ShowsCapturedStdout(t *testing.T) {
	m := New(passingDetail())
	m = m.SetSize(80, 20)

	view := m.View()
	if !strings.Contains(view, "line one") || !strings.Contains(view, "line two") || !strings.Contains(view, "line three") {
		t.Fatalf("View() = %q, want it to contain the captured stdout lines", view)
	}
	if !strings.Contains(view, "PASS") {
		t.Fatalf("View() = %q, want the PASS outcome label visible", view)
	}
}

// TestNew_FailingTest_ShowsTracebackAndStreams triangulates against a
// failure: traceback, stdout, and stderr must all be visible together.
func TestNew_FailingTest_ShowsTracebackAndStreams(t *testing.T) {
	m := New(failingDetail())
	m = m.SetSize(80, 20)

	view := m.View()
	for _, want := range []string{"AssertionError: boom", "setup done", "warn: something", "FAIL"} {
		if !strings.Contains(view, want) {
			t.Errorf("View() = %q, want it to contain %q", view, want)
		}
	}
}

// TestZeroValueModel_IsIdle proves the zero-value Model (before any Enter
// keypress on the run screen) renders an actionable idle message and is
// safe to Update against.
func TestZeroValueModel_IsIdle(t *testing.T) {
	var m Model
	view := m.View()
	if !strings.Contains(view, "no test selected") {
		t.Fatalf("View() on zero-value Model = %q, want an idle message", view)
	}

	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	if cmd != nil {
		t.Fatalf("Update() on an inactive Model returned a non-nil cmd, want nil")
	}
	if updated.View() != view {
		t.Fatalf("Update() on an inactive Model changed its View(), want it to stay idle")
	}
}

// TestSearch_ConfirmedQuery_JumpsToFirstMatch covers "scrollable and
// searchable" (spec: verbose-output): typing a query and confirming it
// scrolls the viewport so the first matching line is visible.
func TestSearch_ConfirmedQuery_JumpsToFirstMatch(t *testing.T) {
	detail := runscreen.TestDetail{
		ID:     "t",
		Status: runscreen.StatusPass,
		Stdout: strings.Repeat("filler\n", 30) + "NEEDLE here\n" + strings.Repeat("filler\n", 30),
	}
	m := New(detail)
	m = m.SetSize(80, 5) // small viewport: NEEDLE is far past the initial visible window

	view := m.View()
	if strings.Contains(view, "NEEDLE here") {
		t.Fatalf("precondition failed: NEEDLE already visible before searching")
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	if !m.Searching() {
		t.Fatalf("Searching() after '/' = false, want true")
	}

	for _, r := range "NEEDLE" {
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	if m.Searching() {
		t.Fatalf("Searching() after Enter = true, want false (search confirmed)")
	}
	view = m.View()
	if !strings.Contains(view, "NEEDLE here") {
		t.Fatalf("View() after confirming search = %q, want the viewport scrolled to show the match", view)
	}
}

// TestSearch_NextMatch_CyclesToSecondOccurrence triangulates: with two
// matches, 'n' after the first confirmed search must jump past the first
// occurrence to the second.
func TestSearch_NextMatch_CyclesToSecondOccurrence(t *testing.T) {
	detail := runscreen.TestDetail{
		ID:     "t",
		Status: runscreen.StatusPass,
		Stdout: "NEEDLE first\n" + strings.Repeat("filler\n", 30) + "NEEDLE second\n" + strings.Repeat("filler\n", 30),
	}
	m := New(detail)
	m = m.SetSize(80, 3)

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	for _, r := range "NEEDLE" {
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	if view := m.View(); !strings.Contains(view, "NEEDLE first") {
		t.Fatalf("View() after confirming search = %q, want the first match visible", view)
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if view := m.View(); !strings.Contains(view, "NEEDLE second") {
		t.Fatalf("View() after 'n' = %q, want the second match visible", view)
	}
}

// TestSearch_CancelWithEsc_DiscardsQuery proves Esc while searching cancels
// the in-progress query rather than leaving stale search state -- and
// Searching() flips back to false so the root model knows Esc should now
// navigate back instead of being swallowed here.
func TestSearch_CancelWithEsc_DiscardsQuery(t *testing.T) {
	m := New(passingDetail())
	m = m.SetSize(80, 20)

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})

	if m.Searching() {
		t.Fatalf("Searching() after Esc = true, want false")
	}
}

// TestSetSize_WindowsLongContent proves the viewport actually windows
// (scrollable, not just a flat dump) -- with a small height and content
// longer than it, the last line must not be visible until scrolled.
func TestSetSize_WindowsLongContent(t *testing.T) {
	detail := runscreen.TestDetail{
		ID:     "t",
		Status: runscreen.StatusPass,
		Stdout: strings.Repeat("filler line\n", 50) + "TAIL MARKER\n",
	}
	m := New(detail)
	m = m.SetSize(80, 3)

	view := m.View()
	if strings.Contains(view, "TAIL MARKER") {
		t.Fatalf("View() with a 3-line viewport showed content far past the fold, want it clipped until scrolled")
	}
}
