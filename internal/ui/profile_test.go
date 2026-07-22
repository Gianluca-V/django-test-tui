package ui

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/environment"
)

// fakeEnvironmentProfileSelector is a test double for
// EnvironmentProfileSelector -- internal/ui depends only on this interface,
// never cmd/runner's concrete holder type, mirroring fakeEngineSelector.
type fakeEnvironmentProfileSelector struct {
	err      error
	selected string
	calls    int
}

func (f *fakeEnvironmentProfileSelector) SelectProfile(name string) error {
	f.calls++
	f.selected = name
	return f.err
}

func twoEnvProfiles() []environment.Profile {
	return []environment.Profile{{Name: "dev"}, {Name: "ci"}}
}

// TestModel_WindowSizeMsg_NoEnvironmentProfiles_DoesNotPanic is a
// regression guard mirroring
// TestModel_WindowSizeMsg_NoEngineChoices_DoesNotPanic: the overwhelming
// majority of projects never configure 2+ named environment profiles, so a
// real tea.Program's startup tea.WindowSizeMsg must never panic against the
// seeded (but never shown) profilepicker.Model.
func TestModel_WindowSizeMsg_NoEnvironmentProfiles_DoesNotPanic(t *testing.T) {
	m := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{})

	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = updated.(Model)

	if m.width != 100 || m.height != 30 {
		t.Fatalf("width/height = %d/%d, want 100/30", m.width, m.height)
	}
}

// TestModel_WithEnvironmentProfiles_TwoProfiles_ShowsPickerBeforeDiscovery
// covers the entry point (spec: profile-picker-ui, "Multiple profiles
// prompt selection"): 2+ profiles must show the profile-picker screen and
// withhold discovery until a choice is confirmed.
func TestModel_WithEnvironmentProfiles_TwoProfiles_ShowsPickerBeforeDiscovery(t *testing.T) {
	m := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{}).
		WithEnvironmentProfiles(twoEnvProfiles(), &fakeEnvironmentProfileSelector{})

	if m.screen != ScreenProfilePicker {
		t.Fatalf("screen = %v, want ScreenProfilePicker", m.screen)
	}
	view := m.View()
	if !strings.Contains(view, "dev") || !strings.Contains(view, "ci") {
		t.Errorf("View() = %q, want both profile choices listed", view)
	}

	if cmd := m.Init(); cmd != nil {
		if _, ok := cmd().(treeDiscoveredMsg); ok {
			t.Fatal("Init() dispatched discovery immediately, want it withheld until the profile pick lands")
		}
	}
}

// TestModel_WithEnvironmentProfiles_ZeroOrOne_LeavesModelUnchanged is the
// non-regression proof (spec: profile-picker-ui, "Single/no-profile fast
// path"): 0 or 1 configured profile must never show the picker -- discovery
// runs immediately in Init, exactly as before this change.
func TestModel_WithEnvironmentProfiles_ZeroOrOne_LeavesModelUnchanged(t *testing.T) {
	cases := []struct {
		name     string
		profiles []environment.Profile
	}{
		{name: "zero", profiles: nil},
		{name: "one", profiles: []environment.Profile{{Name: "dev"}}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{}).
				WithEnvironmentProfiles(tc.profiles, &fakeEnvironmentProfileSelector{})

			if m.screen != ScreenDiscovery {
				t.Fatalf("screen = %v, want ScreenDiscovery (no picker)", m.screen)
			}

			cmd := m.Init()
			if cmd == nil {
				t.Fatal("Init() cmd = nil, want a discovery command")
			}
			msg := cmd()
			if _, ok := msg.(treeDiscoveredMsg); !ok {
				t.Fatalf("Init() cmd() = %T, want treeDiscoveredMsg (discovery runs immediately)", msg)
			}
		})
	}
}

// TestModel_ProfilePickerConfirm_SelectsProfileThenDiscovers drives the
// full flow: confirm a choice on the picker -> the selector is called with
// it -> discovery then runs, mirroring
// TestModel_EnginePickerConfirm_SelectsEngineThenDiscovers.
func TestModel_ProfilePickerConfirm_SelectsProfileThenDiscovers(t *testing.T) {
	selector := &fakeEnvironmentProfileSelector{}
	m := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{}).
		WithEnvironmentProfiles(twoEnvProfiles(), selector)

	// Move down to "ci" (second item) and confirm.
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = updated.(Model)
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)

	if m.screen != ScreenDiscovery {
		t.Fatalf("screen after confirming = %v, want ScreenDiscovery", m.screen)
	}
	if cmd == nil {
		t.Fatal("Update() cmd = nil after confirming, want the profile-selection dispatch")
	}

	msg := cmd()
	if selector.calls != 1 || selector.selected != "ci" {
		t.Fatalf("selector calls=%d selected=%q, want 1 call with %q", selector.calls, selector.selected, "ci")
	}
	selMsg, ok := msg.(profileSelectedMsg)
	if !ok {
		t.Fatalf("Update() cmd() = %T, want profileSelectedMsg", msg)
	}
	if selMsg.err != nil {
		t.Fatalf("profileSelectedMsg.err = %v, want nil", selMsg.err)
	}

	updated, discCmd := m.Update(selMsg)
	m = updated.(Model)
	if discCmd == nil {
		t.Fatal("Update(profileSelectedMsg) cmd = nil, want discoverCmd to fire")
	}
	discMsg := discCmd()
	if _, ok := discMsg.(treeDiscoveredMsg); !ok {
		t.Fatalf("discCmd() = %T, want treeDiscoveredMsg", discMsg)
	}

	final, _ := m.Update(discMsg)
	fm := final.(Model)
	if fm.discoveryState != discoveryReady {
		t.Fatalf("discoveryState after post-pick discovery = %v, want discoveryReady", fm.discoveryState)
	}
}

// TestModel_ProfilePickerConfirm_SelectorError_ShowsDiscoveryError covers
// the defensive error path, mirroring
// TestModel_EnginePickerConfirm_SelectorError_ShowsDiscoveryError.
func TestModel_ProfilePickerConfirm_SelectorError_ShowsDiscoveryError(t *testing.T) {
	wantErr := errors.New("boom")
	selector := &fakeEnvironmentProfileSelector{err: wantErr}
	m := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{}).
		WithEnvironmentProfiles(twoEnvProfiles(), selector)

	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	msg := cmd()

	final, _ := m.Update(msg)
	fm := final.(Model)
	if fm.discoveryState != discoveryError {
		t.Fatalf("discoveryState = %v, want discoveryError", fm.discoveryState)
	}
	if fm.discoveryErr == nil || fm.discoveryErr.Error() != "boom" {
		t.Fatalf("discoveryErr = %v, want %v", fm.discoveryErr, wantErr)
	}
}

// TestModel_EnginePickerThenProfilePicker_BothResolveBeforeDiscovery covers
// the combined-gate ordering: when BOTH a genuine engine coexistence AND
// 2+ named environment profiles are configured, the engine picker resolves
// first (screen priority given to whichever WithEngineChoices/
// WithEnvironmentProfiles set first, see WithEnvironmentProfiles's own
// screen guard), then the profile picker, and only then does discovery run.
func TestModel_EnginePickerThenProfilePicker_BothResolveBeforeDiscovery(t *testing.T) {
	engineSelector := &fakeEngineSelector{}
	profileSelector := &fakeEnvironmentProfileSelector{}
	m := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{}).
		WithEngineChoices([]string{"django", "pytest"}, engineSelector).
		WithEnvironmentProfiles(twoEnvProfiles(), profileSelector)

	if m.screen != ScreenEnginePicker {
		t.Fatalf("screen = %v, want ScreenEnginePicker (resolves first)", m.screen)
	}
	if cmd := m.Init(); cmd != nil {
		if _, ok := cmd().(treeDiscoveredMsg); ok {
			t.Fatal("Init() dispatched discovery immediately, want it withheld")
		}
	}

	// Confirm the engine choice.
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	engMsg := cmd()
	updated, cmd = m.Update(engMsg)
	m = updated.(Model)

	if m.screen != ScreenProfilePicker {
		t.Fatalf("screen after engine pick = %v, want ScreenProfilePicker", m.screen)
	}
	if cmd != nil {
		if _, ok := cmd().(treeDiscoveredMsg); ok {
			t.Fatal("discovery ran before the profile pick landed")
		}
	}

	// Confirm the profile choice.
	updated, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	profMsg := cmd()
	updated, discCmd := m.Update(profMsg)
	m = updated.(Model)

	if m.screen != ScreenDiscovery {
		t.Fatalf("screen after profile pick = %v, want ScreenDiscovery", m.screen)
	}
	if discCmd == nil {
		t.Fatal("Update(profileSelectedMsg) cmd = nil, want discoverCmd to fire")
	}
	if _, ok := discCmd().(treeDiscoveredMsg); !ok {
		t.Fatal("discCmd() did not produce treeDiscoveredMsg")
	}
	if engineSelector.selected != "django" || profileSelector.selected != "dev" {
		t.Fatalf("engineSelector.selected=%q profileSelector.selected=%q, want django/dev", engineSelector.selected, profileSelector.selected)
	}
}
