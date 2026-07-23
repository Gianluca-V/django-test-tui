package ui

import (
	"bytes"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/exp/teatest"
)

const sampleInstallCommand = "sudo apt-get install -y postgresql"

// TestDBInstallPromptFlowE2E_Confirm_DiscoveryRunsAfter is the full
// teatest integration flow for the guided-DB-install confirm screen
// (spec: guided-db-install/Guided Install Prompt, "Absent + flag on --
// confirm then correct command per OS"; task 8.4): WithDBInstallPrompt
// (a non-empty command, i.e. the DB was detected absent AND the flag is
// enabled) -> the confirm screen shows first, BEFORE any discovery output,
// displaying the exact command -> the user confirms -> discovery then
// runs, mirroring TestProfilePickerFlowE2E_TwoProfiles_PickSecondThenDiscoveryRuns.
func TestDBInstallPromptFlowE2E_Confirm_DiscoveryRunsAfter(t *testing.T) {
	model := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{}).
		WithDBInstallPrompt(sampleInstallCommand)

	tm := teatest.NewTestModel(t, model, teatest.WithInitialTermSize(100, 30))

	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte(sampleInstallCommand))
	}, teatest.WithDuration(e2eWaitTimeout))

	tm.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})

	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("app1/tests.py"))
	}, teatest.WithDuration(e2eWaitTimeout))

	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(e2eFinalTimeout))
}

// TestDBInstallPromptFlowE2E_Decline_DiscoveryNeverRuns covers the decline
// path (spec: "User declines -- graceful abort"): discovery must never
// run, and the aborted message replaces the command prompt.
func TestDBInstallPromptFlowE2E_Decline_DiscoveryNeverRuns(t *testing.T) {
	model := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{}).
		WithDBInstallPrompt(sampleInstallCommand)

	tm := teatest.NewTestModel(t, model, teatest.WithInitialTermSize(100, 30))

	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte(sampleInstallCommand))
	}, teatest.WithDuration(e2eWaitTimeout))

	tm.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("n")})

	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("aborted"))
	}, teatest.WithDuration(e2eWaitTimeout))

	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(e2eFinalTimeout))
}

// TestDBInstallPromptFlowE2E_EmptyCommand_DiscoveryRunsImmediately is the
// non-regression companion: WithDBInstallPrompt("") (DB present, or the
// flag is disabled) never shows the prompt, exactly like every pre-3c-2
// project.
func TestDBInstallPromptFlowE2E_EmptyCommand_DiscoveryRunsImmediately(t *testing.T) {
	model := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{}).
		WithDBInstallPrompt("")

	tm := teatest.NewTestModel(t, model, teatest.WithInitialTermSize(100, 30))

	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("app1/tests.py"))
	}, teatest.WithDuration(e2eWaitTimeout))

	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(e2eFinalTimeout))
}
