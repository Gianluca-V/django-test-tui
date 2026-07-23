package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/environment"
)

// TestModel_WithDBInstallPrompt_ShowsScreenBeforeDiscovery covers the
// entry point (spec: guided-db-install/Guided Install Prompt): a non-empty
// command must show ScreenDBInstallConfirm and withhold discovery until
// resolved.
func TestModel_WithDBInstallPrompt_ShowsScreenBeforeDiscovery(t *testing.T) {
	m := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{}).
		WithDBInstallPrompt(sampleInstallCommand)

	if m.screen != ScreenDBInstallConfirm {
		t.Fatalf("screen = %v, want ScreenDBInstallConfirm", m.screen)
	}
	view := m.View()
	if !strings.Contains(view, sampleInstallCommand) {
		t.Errorf("View() = %q, want the exact command listed", view)
	}

	if cmd := m.Init(); cmd != nil {
		if _, ok := cmd().(treeDiscoveredMsg); ok {
			t.Fatal("Init() dispatched discovery immediately, want it withheld until resolved")
		}
	}
}

// TestModel_WithDBInstallPrompt_Empty_LeavesModelUnchanged is the
// non-regression proof: an empty command (DB present, or the flag
// disabled) never shows the prompt.
func TestModel_WithDBInstallPrompt_Empty_LeavesModelUnchanged(t *testing.T) {
	m := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{}).
		WithDBInstallPrompt("")

	if m.screen != ScreenDiscovery {
		t.Fatalf("screen = %v, want ScreenDiscovery", m.screen)
	}

	cmd := m.Init()
	if cmd == nil {
		t.Fatal("Init() cmd = nil, want a discovery command")
	}
	if _, ok := cmd().(treeDiscoveredMsg); !ok {
		t.Fatal("Init() cmd() did not produce treeDiscoveredMsg")
	}
}

// TestModel_DBInstallConfirm_ConfirmedThenDiscoveryRuns drives the full
// confirm flow at the Update level.
func TestModel_DBInstallConfirm_ConfirmedThenDiscoveryRuns(t *testing.T) {
	m := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{}).
		WithDBInstallPrompt(sampleInstallCommand)

	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	m = updated.(Model)

	if m.screen != ScreenDiscovery {
		t.Fatalf("screen after confirm = %v, want ScreenDiscovery", m.screen)
	}
	if cmd == nil {
		t.Fatal("Update() cmd = nil after confirming, want discoverCmd")
	}
	if _, ok := cmd().(treeDiscoveredMsg); !ok {
		t.Fatal("Update() cmd() did not produce treeDiscoveredMsg after confirm")
	}
}

// TestModel_DBInstallConfirm_DeclinedThenDiscoveryNeverRuns covers the
// decline path: the screen stays on ScreenDBInstallConfirm and discovery
// is never dispatched.
func TestModel_DBInstallConfirm_DeclinedThenDiscoveryNeverRuns(t *testing.T) {
	m := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{}).
		WithDBInstallPrompt(sampleInstallCommand)

	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("n")})
	m = updated.(Model)

	if m.screen != ScreenDBInstallConfirm {
		t.Fatalf("screen after decline = %v, want ScreenDBInstallConfirm (aborted, stays put)", m.screen)
	}
	if cmd != nil {
		if _, ok := cmd().(treeDiscoveredMsg); ok {
			t.Fatal("Update() dispatched discovery after decline, want it never to run")
		}
	}
	if !strings.Contains(m.View(), "abort") && !strings.Contains(strings.ToLower(m.View()), "abort") {
		t.Errorf("View() after decline = %q, want an abort message", m.View())
	}
}

// TestModel_WithDBInstallPrompt_EngineOrProfilePickerPending_YieldsPriority
// mirrors WithEnvironmentProfiles's own priority-chain guard: when a
// genuine engine coexistence (or a 2+ profile pick) is ALSO pending, that
// screen keeps priority -- the DB install prompt only takes over once
// those resolve.
func TestModel_WithDBInstallPrompt_EngineOrProfilePickerPending_YieldsPriority(t *testing.T) {
	m := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{}).
		WithEngineChoices([]string{"django", "pytest"}, &fakeEngineSelector{}).
		WithDBInstallPrompt(sampleInstallCommand)

	if m.screen != ScreenEnginePicker {
		t.Fatalf("screen = %v, want ScreenEnginePicker (engine pick still pending)", m.screen)
	}

	m2 := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{}).
		WithEnvironmentProfiles([]environment.Profile{{Name: "dev"}, {Name: "ci"}}, &fakeEnvironmentProfileSelector{}).
		WithDBInstallPrompt(sampleInstallCommand)

	if m2.screen != ScreenProfilePicker {
		t.Fatalf("screen = %v, want ScreenProfilePicker (profile pick still pending)", m2.screen)
	}
}
