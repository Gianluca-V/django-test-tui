package ui

import (
	tea "github.com/charmbracelet/bubbletea"
)

// EnvironmentProfileSelector receives the user's confirmed choice from the
// profile-picker screen once shown for 2+ configured runner.yaml named
// environment profiles (spec: profile-picker-ui, "Multiple profiles prompt
// selection") and applies it to the composition root's environment-profile
// selection before the next run starts. internal/ui depends only on this
// interface, never on cmd/runner's concrete holder type -- cmd/runner wires
// it to mutate the shared profile selection used by projectRunner (design:
// "UI depends on interfaces, not concretes"), mirroring EngineSelector.
type EnvironmentProfileSelector interface {
	SelectProfile(name string) error
}

// profileSelectedMsg is the terminal message produced by selectProfileCmd:
// nil err means the composition root's environment-profile selection now
// reflects the user's pick and discovery may proceed; a non-nil err means
// the pick could not be applied (defensive -- the picker only ever offers
// names the composition root itself produced), mirroring engineSelectedMsg.
type profileSelectedMsg struct {
	err error
}

// selectProfileCmd runs EnvironmentProfileSelector.SelectProfile as a
// tea.Cmd -- applying the pick mutates composition-root state, so it must
// never run inline inside Update, per the bubbletea-tui skill's hard rule
// (mirrors selectEngineCmd).
func selectProfileCmd(sel EnvironmentProfileSelector, choice string) tea.Cmd {
	return func() tea.Msg {
		return profileSelectedMsg{err: sel.SelectProfile(choice)}
	}
}
