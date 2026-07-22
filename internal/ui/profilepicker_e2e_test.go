package ui

import (
	"bytes"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/exp/teatest"

	"github.com/gianluca-v/django-test-tui/internal/environment"
)

// TestProfilePickerFlowE2E_TwoProfiles_PickSecondThenDiscoveryRuns is the
// full teatest integration flow for the profile picker (spec:
// profile-picker-ui, "Multiple profiles prompt selection"; task 5.4):
// WithEnvironmentProfiles(2 profiles) -> the picker screen shows first,
// BEFORE any discovery output -> the user navigates to the second profile
// and confirms -> the confirmed choice reaches
// EnvironmentProfileSelector.SelectProfile -> discovery then runs -- all
// driven through a real tea.Program, mirroring
// TestEnginePickerFlowE2E_CoexistenceThenPickPytest_DiscoveryUsesPytest.
func TestProfilePickerFlowE2E_TwoProfiles_PickSecondThenDiscoveryRuns(t *testing.T) {
	selector := &fakeEnvironmentProfileSelector{}
	profiles := []environment.Profile{{Name: "dev"}, {Name: "ci"}}

	model := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{}).
		WithEnvironmentProfiles(profiles, selector)

	tm := teatest.NewTestModel(t, model, teatest.WithInitialTermSize(100, 30))

	// The picker shows first -- discovery is withheld until a choice is
	// confirmed.
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("Multiple environment profiles configured"))
	}, teatest.WithDuration(e2eWaitTimeout))

	// Move down to "ci" and confirm.
	tm.Send(tea.KeyMsg{Type: tea.KeyDown})
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter})

	// Discovery now runs -- the rendered tree proves the picker resolved
	// and discovery was no longer withheld.
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("app1/tests.py"))
	}, teatest.WithDuration(e2eWaitTimeout))

	if selector.selected != "ci" {
		t.Fatalf("selector.selected = %q, want %q", selector.selected, "ci")
	}

	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(e2eFinalTimeout))
}

// TestProfilePickerFlowE2E_NoMultipleProfiles_DiscoveryRunsImmediately is
// the non-regression companion: without WithEnvironmentProfiles (or with
// fewer than 2 profiles), discovery runs immediately and the picker is
// never shown, exactly like every pre-PR5 project.
func TestProfilePickerFlowE2E_NoMultipleProfiles_DiscoveryRunsImmediately(t *testing.T) {
	model := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{})

	tm := teatest.NewTestModel(t, model, teatest.WithInitialTermSize(100, 30))

	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("app1/tests.py"))
	}, teatest.WithDuration(e2eWaitTimeout))

	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(e2eFinalTimeout))
}
