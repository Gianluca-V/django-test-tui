package ui

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/ui/settings"
)

// SettingsStore persists and applies the flat configuration edited in the
// in-app Settings panel (see internal/ui/settings and ScreenSettings). The
// composition root implements it:
//
//   - Load returns the current merged config (runner.yaml + overlay) to seed
//     the panel.
//   - ApplyDiscovery updates the in-memory engine so the NEXT discovery uses
//     the new source roots / test base classes -- synchronous, I/O-free.
//   - Persist writes the whole Values set to the runner.local.yaml overlay --
//     filesystem I/O, always run inside a tea.Cmd (persistSettingsCmd).
//
// internal/ui depends only on this interface, never on internal/config or
// internal/engine directly. A nil SettingsStore (until WithSettings is
// called) makes the panel read-only.
type SettingsStore interface {
	Load() settings.Values
	ApplyDiscovery(sourceRoots, testBaseClasses []string)
	Persist(settings.Values) error
}

// WithSettings returns m wired to persist/apply Settings-panel edits through
// store, and seeds the panel with store's current values. A nil store leaves
// the panel read-only.
func (m Model) WithSettings(store SettingsStore) Model {
	if store == nil {
		return m
	}
	m.settingsStore = store
	m.settingsScreen = settings.New(store.Load())
	return m
}

// settingsSavedMsg reports the outcome of persisting the overlay file.
type settingsSavedMsg struct{ err error }

// persistSettingsCmd writes v to the overlay file off the Update goroutine.
func persistSettingsCmd(store SettingsStore, v settings.Values) tea.Cmd {
	return func() tea.Msg {
		return settingsSavedMsg{err: store.Persist(v)}
	}
}
