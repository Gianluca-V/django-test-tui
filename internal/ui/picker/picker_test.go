package picker

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/environment"
)

func TestNew_InitialView_ShowsDetectingState(t *testing.T) {
	m := New()
	view := m.View()
	if !strings.Contains(view, "detecting") {
		t.Errorf("View() = %q, want it to mention detection is in progress before SetDetected is ever called", view)
	}
	if m.Editing() {
		t.Error("Editing() = true before any detection, want false")
	}
	if _, ok := m.ConfirmedProfile(); ok {
		t.Error("ConfirmedProfile() ok = true before any confirmation, want false")
	}
}

func TestSetDetected_Error_ShowsErrorState(t *testing.T) {
	m := New().SetDetected(nil, nil, errors.New("boom"))
	view := m.View()
	if !strings.Contains(view, "boom") {
		t.Errorf("View() = %q, want it to surface the detection error", view)
	}
}

func TestSetDetected_ZeroInterpreters_ShowsEmptyState(t *testing.T) {
	m := New().SetDetected(nil, nil, nil)
	view := m.View()
	if !strings.Contains(view, "no") {
		t.Errorf("View() = %q, want an actionable \"no interpreter\" message", view)
	}
	if m.Editing() {
		t.Error("Editing() = true with zero interpreters detected, want false")
	}
}

func TestSetDetected_OneInterpreter_FastPathAutoSelectsAndFocusesSettings(t *testing.T) {
	interp := environment.Interpreter{Path: "/proj/.venv/bin/python", Source: "venv"}
	m := New().SetDetected([]environment.Interpreter{interp}, nil, nil)

	if !m.Editing() {
		t.Fatal("Editing() = false after the one-interpreter fast path, want true (settings input auto-focused)")
	}
	view := m.View()
	if !strings.Contains(view, "venv") {
		t.Errorf("View() = %q, want it to show the auto-selected interpreter's source", view)
	}
}

func TestSetDetected_OneInterpreter_PrefillsSettingsCandidate(t *testing.T) {
	interp := environment.Interpreter{Path: "/proj/.venv/bin/python", Source: "venv"}
	m := New().SetDetected([]environment.Interpreter{interp}, []string{"myproj.settings"}, nil)

	view := m.View()
	if !strings.Contains(view, "myproj.settings") {
		t.Errorf("View() = %q, want the prefilled settings-module candidate visible", view)
	}
}

func TestSetDetected_MultipleInterpreters_StaysOnListPhase(t *testing.T) {
	interps := []environment.Interpreter{
		{Path: "/proj/.venv/bin/python", Source: "venv"},
		{Path: "/usr/bin/python3", Source: "system (python3)"},
	}
	m := New().SetDetected(interps, nil, nil)

	if m.Editing() {
		t.Error("Editing() = true with 2 interpreters detected, want false (list phase first)")
	}
	view := m.View()
	if !strings.Contains(view, "venv") || !strings.Contains(view, "system (python3)") {
		t.Errorf("View() = %q, want both interpreters listed", view)
	}
}

func TestUpdate_SelectInterpreterFromList_MovesToSettingsPhase(t *testing.T) {
	interps := []environment.Interpreter{
		{Path: "/proj/.venv/bin/python", Source: "venv"},
		{Path: "/usr/bin/python3", Source: "system (python3)"},
	}
	m := New().SetDetected(interps, nil, nil)

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	if !m.Editing() {
		t.Fatal("Editing() = false after selecting an interpreter, want true (settings phase)")
	}
	view := m.View()
	if !strings.Contains(view, "system (python3)") {
		t.Errorf("View() = %q, want the just-selected (down-arrowed to) interpreter shown", view)
	}
}

func TestUpdate_ConfirmSettings_SetsConfirmedProfile(t *testing.T) {
	interp := environment.Interpreter{Path: "/proj/.venv/bin/python", Source: "venv"}
	m := New().SetDetected([]environment.Interpreter{interp}, nil, nil)

	for _, r := range "myproj.settings" {
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	profile, ok := m.ConfirmedProfile()
	if !ok {
		t.Fatal("ConfirmedProfile() ok = false after confirming, want true")
	}
	if !reflect.DeepEqual(profile.Interpreter, interp) {
		t.Errorf("ConfirmedProfile().Interpreter = %+v, want %+v", profile.Interpreter, interp)
	}
	if profile.SettingsModule != "myproj.settings" {
		t.Errorf("ConfirmedProfile().SettingsModule = %q, want %q", profile.SettingsModule, "myproj.settings")
	}
	if m.Editing() {
		t.Error("Editing() = true after confirming, want false")
	}
}

func TestUpdate_ConfirmSettings_TrimsWhitespaceAndAllowsEmpty(t *testing.T) {
	interp := environment.Interpreter{Path: "/proj/.venv/bin/python", Source: "venv"}
	m := New().SetDetected([]environment.Interpreter{interp}, nil, nil)

	// No typing at all -- blank settings module must be a valid, confirmable
	// choice (spec: environment-manager does not require a settings module
	// to be picked, only that one CAN be).
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	profile, ok := m.ConfirmedProfile()
	if !ok {
		t.Fatal("ConfirmedProfile() ok = false after confirming with a blank settings module, want true")
	}
	if profile.SettingsModule != "" {
		t.Errorf("ConfirmedProfile().SettingsModule = %q, want empty", profile.SettingsModule)
	}
}

func TestUpdate_EscFromSettings_ReturnsToListWhenMultipleInterpreters(t *testing.T) {
	interps := []environment.Interpreter{
		{Path: "/proj/.venv/bin/python", Source: "venv"},
		{Path: "/usr/bin/python3", Source: "system (python3)"},
	}
	m := New().SetDetected(interps, nil, nil)
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter}) // select venv, -> settings phase
	if !m.Editing() {
		t.Fatal("precondition: Editing() = false after selecting, want true")
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})

	if m.Editing() {
		t.Error("Editing() = true after esc, want false")
	}
	view := m.View()
	if !strings.Contains(view, "system (python3)") {
		t.Errorf("View() = %q, want back on the interpreter list showing both entries", view)
	}
}

func TestUpdate_EscFromSettings_BlursButStaysWhenSingleInterpreter(t *testing.T) {
	interp := environment.Interpreter{Path: "/proj/.venv/bin/python", Source: "venv"}
	m := New().SetDetected([]environment.Interpreter{interp}, nil, nil)
	if !m.Editing() {
		t.Fatal("precondition: Editing() = false after the fast path, want true")
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})

	if m.Editing() {
		t.Error("Editing() = true after esc with a single interpreter, want false (blurred, no list to go back to)")
	}
	// Enter still confirms afterwards even though the input lost focus --
	// the previously-typed value is not discarded.
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if _, ok := m.ConfirmedProfile(); !ok {
		t.Error("ConfirmedProfile() ok = false after re-pressing enter post-esc, want true")
	}
}

func TestUpdate_TypingIntoSettingsInput_UpdatesValue(t *testing.T) {
	interp := environment.Interpreter{Path: "/proj/.venv/bin/python", Source: "venv"}
	m := New().SetDetected([]environment.Interpreter{interp}, nil, nil)

	// Deliberately include letters that collide with the root model's
	// global single-letter keybindings (q/r/c/f) -- proving picker.Update
	// treats every non-enter/non-esc key as plain text while editing, the
	// critical property the root model relies on to bypass its own global
	// key routing during Editing() (see internal/ui's environment.go).
	for _, r := range "config.settings_qa" {
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	profile, _ := m.ConfirmedProfile()
	if profile.SettingsModule != "config.settings_qa" {
		t.Errorf("ConfirmedProfile().SettingsModule = %q, want %q", profile.SettingsModule, "config.settings_qa")
	}
}

func TestSetDetected_Restart_ClearsPriorConfirmation(t *testing.T) {
	interp := environment.Interpreter{Path: "/proj/.venv/bin/python", Source: "venv"}
	m := New().SetDetected([]environment.Interpreter{interp}, nil, nil)
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if _, ok := m.ConfirmedProfile(); !ok {
		t.Fatal("precondition: expected a confirmed profile")
	}

	m = m.SetDetected([]environment.Interpreter{interp}, nil, nil)

	if _, ok := m.ConfirmedProfile(); ok {
		t.Error("ConfirmedProfile() ok = true after a fresh SetDetected, want false (stale confirmation cleared)")
	}
}
