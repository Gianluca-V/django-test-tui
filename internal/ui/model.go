// Package ui implements the root Bubble Tea model for the django-test-tui
// runner. It composes the discovery, run, verbose, and history screens
// behind a single Elm-architecture Model/Update/View.
package ui

import (
	tea "github.com/charmbracelet/bubbletea"
)

// Model is the root Bubble Tea model. It currently has no sub-models wired
// in; later phases attach discovery/run/verbose/history screens here.
type Model struct{}

// NewModel constructs the root Model in its initial state.
func NewModel() Model {
	return Model{}
}

// Init satisfies tea.Model. The skeleton has no startup command yet.
func (m Model) Init() tea.Cmd {
	return nil
}

// Update satisfies tea.Model. Global quit keys are handled here, before any
// routing to sub-models, per the bubbletea-tui skill's root-Model contract.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.Type {
		case tea.KeyCtrlC:
			return m, tea.Quit
		case tea.KeyRunes:
			if string(msg.Runes) == "q" {
				return m, tea.Quit
			}
		}
	}
	return m, nil
}

// View satisfies tea.Model. The skeleton renders a placeholder string; real
// screens land in later phases.
func (m Model) View() string {
	return "django-test-tui\n\npress q or ctrl+c to quit\n"
}
