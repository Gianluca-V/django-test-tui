package ui

import (
	tea "github.com/charmbracelet/bubbletea"
)

// EngineSelector receives the user's confirmed engine choice from the
// engine-picker screen once shown for a genuine manage.py+pytest-config
// coexistence (spec: engine-selection, "Coexistence prompt") and applies
// it to the composition root's engine selection before discovery runs.
// internal/ui depends only on this interface, never on internal/engine's
// concrete Engine type -- cmd/runner wires it to mutate the shared engine
// selection used by projectDiscoverer/projectRunner (design: "UI depends
// on interfaces, not concretes").
type EngineSelector interface {
	SelectEngine(name string) error
}

// engineSelectedMsg is the terminal message produced by selectEngineCmd:
// nil err means the composition root's engine selection now reflects the
// user's pick and discovery may proceed; a non-nil err means the pick
// could not be applied (defensive -- the picker only ever offers names the
// composition root itself produced).
type engineSelectedMsg struct {
	err error
}

// selectEngineCmd runs EngineSelector.SelectEngine as a tea.Cmd -- applying
// the pick may involve constructing a real engine.Engine (e.g. extracting
// nothing itself, but keeping this off the Update goroutine mirrors every
// other injected-interface call in this package), so it must never run
// inline inside Update, per the bubbletea-tui skill's hard rule.
func selectEngineCmd(sel EngineSelector, choice string) tea.Cmd {
	return func() tea.Msg {
		return engineSelectedMsg{err: sel.SelectEngine(choice)}
	}
}
