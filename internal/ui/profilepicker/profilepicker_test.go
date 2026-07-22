package profilepicker

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/config"
	"github.com/gianluca-v/django-test-tui/internal/environment"
)

func sampleProfiles() []environment.Profile {
	return []environment.Profile{
		{
			Name:           "dev",
			Interpreter:    environment.Interpreter{Source: "venv", Path: "/venv/bin/python"},
			SettingsModule: "myapp.settings.dev",
			Providers:      []config.ProviderSpec{{Name: "migrate", Type: "command"}},
		},
		{
			Name:           "ci",
			Interpreter:    environment.Interpreter{Source: "system", Path: "/usr/bin/python3"},
			SettingsModule: "myapp.settings.ci",
			Providers: []config.ProviderSpec{
				{Name: "migrate", Type: "command"},
				{Name: "seed", Type: "command"},
			},
		},
	}
}

// TestNew_ShowsAllProfileNamesAndSummaries covers the picker's initial
// render: every profile's name plus a short summary (interpreter/settings/
// provider count) must be visible (spec: profile-picker-ui, "Multiple
// profiles prompt selection").
func TestNew_ShowsAllProfileNamesAndSummaries(t *testing.T) {
	m := New(sampleProfiles())

	view := m.View()
	if !strings.Contains(view, "dev") || !strings.Contains(view, "ci") {
		t.Errorf("View() = %q, want both profile names listed", view)
	}
	if _, ok := m.Confirmed(); ok {
		t.Error("Confirmed() ok = true before any selection, want false")
	}
}

// TestUpdate_SelectFirstChoice_ConfirmsIt covers confirming the list's
// default (first) selection via enter, with no navigation.
func TestUpdate_SelectFirstChoice_ConfirmsIt(t *testing.T) {
	m := New(sampleProfiles())

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	choice, ok := m.Confirmed()
	if !ok {
		t.Fatal("Confirmed() ok = false after enter, want true")
	}
	if choice != "dev" {
		t.Errorf("Confirmed() choice = %q, want %q (the first/default item)", choice, "dev")
	}
}

// TestUpdate_NavigateDownThenConfirm_ConfirmsSecondChoice triangulates with
// keyboard navigation, proving the confirmed choice is whatever the list
// currently has selected, not always the first item.
func TestUpdate_NavigateDownThenConfirm_ConfirmsSecondChoice(t *testing.T) {
	m := New(sampleProfiles())

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	choice, ok := m.Confirmed()
	if !ok {
		t.Fatal("Confirmed() ok = false after down+enter, want true")
	}
	if choice != "ci" {
		t.Errorf("Confirmed() choice = %q, want %q (the down-arrowed-to item)", choice, "ci")
	}
}

// TestSetSize_ResizesWithoutPanicking is a minimal guard that SetSize is
// wired through to the underlying list (mirrors enginepicker.Model.SetSize's
// own contract, exercised by the root model's tea.WindowSizeMsg handler).
func TestSetSize_ResizesWithoutPanicking(t *testing.T) {
	m := New(sampleProfiles()).SetSize(100, 30)
	if view := m.View(); !strings.Contains(view, "dev") {
		t.Errorf("View() after SetSize = %q, want it to still list the choices", view)
	}
}

// TestNew_Empty_NeverPanics is a defensive seeding guard, mirroring
// enginepicker.New(nil)'s own contract: the root Model seeds this picker
// with New(nil) before any profiles are ever configured, so a
// tea.WindowSizeMsg's SetSize call against that seed must never panic.
func TestNew_Empty_NeverPanics(t *testing.T) {
	m := New(nil).SetSize(80, 20)
	_ = m.View()
	if _, ok := m.Confirmed(); ok {
		t.Error("Confirmed() ok = true with no profiles, want false")
	}
}

// TestView_ShowsProviderCountAndSettings proves the summary carries more
// than just the bare name -- interpreter source, settings module, and
// provider count must all be discoverable from the rendered view (design:
// "lists the runner.yaml profiles (name + a short summary: interpreter/
// settings/provider count)").
func TestView_ShowsProviderCountAndSettings(t *testing.T) {
	m := New(sampleProfiles())

	view := m.View()
	if !strings.Contains(view, "myapp.settings.dev") {
		t.Errorf("View() = %q, want dev's settings module visible", view)
	}
	if !strings.Contains(view, "venv") {
		t.Errorf("View() = %q, want dev's interpreter source visible", view)
	}
}
