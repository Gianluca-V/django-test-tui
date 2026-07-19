package enginepicker

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// TestNew_ShowsBothChoices covers the picker's initial render: both
// candidate engine names must be visible so the user can tell what they
// are choosing between (spec: engine-selection, "Coexistence prompt").
func TestNew_ShowsBothChoices(t *testing.T) {
	m := New([]string{"django", "pytest"})

	view := m.View()
	if !strings.Contains(view, "django") || !strings.Contains(view, "pytest") {
		t.Errorf("View() = %q, want both engine choices listed", view)
	}
	if _, ok := m.Confirmed(); ok {
		t.Error("Confirmed() ok = true before any selection, want false")
	}
}

// TestUpdate_SelectFirstChoice_ConfirmsIt covers confirming the
// list's default (first) selection via enter, with no navigation.
func TestUpdate_SelectFirstChoice_ConfirmsIt(t *testing.T) {
	m := New([]string{"django", "pytest"})

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	choice, ok := m.Confirmed()
	if !ok {
		t.Fatal("Confirmed() ok = false after enter, want true")
	}
	if choice != "django" {
		t.Errorf("Confirmed() choice = %q, want %q (the first/default item)", choice, "django")
	}
}

// TestUpdate_NavigateDownThenConfirm_ConfirmsSecondChoice triangulates
// with keyboard navigation, proving the confirmed choice is whatever the
// list currently has selected, not always the first item.
func TestUpdate_NavigateDownThenConfirm_ConfirmsSecondChoice(t *testing.T) {
	m := New([]string{"django", "pytest"})

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	choice, ok := m.Confirmed()
	if !ok {
		t.Fatal("Confirmed() ok = false after down+enter, want true")
	}
	if choice != "pytest" {
		t.Errorf("Confirmed() choice = %q, want %q (the down-arrowed-to item)", choice, "pytest")
	}
}

// TestSetSize_ResizesWithoutPanicking is a minimal guard that SetSize is
// wired through to the underlying list (mirrors picker.Model.SetSize's own
// contract, exercised by the root model's tea.WindowSizeMsg handler).
func TestSetSize_ResizesWithoutPanicking(t *testing.T) {
	m := New([]string{"django", "pytest"}).SetSize(100, 30)
	if view := m.View(); !strings.Contains(view, "django") {
		t.Errorf("View() after SetSize = %q, want it to still list the choices", view)
	}
}
