package ui

import "github.com/charmbracelet/bubbles/key"

// KeyMap is the root model's global key bindings: quit, help, and screen
// cycling. Per-screen bindings (e.g. the tree component's own KeyMap) are
// merged in by each screen's own help.KeyMap when that screen is active --
// see the bubbletea-tui skill's "Keybinding help footer" decision gate.
type KeyMap struct {
	Quit        key.Binding
	Help        key.Binding
	NextScreen  key.Binding
	PrevScreen  key.Binding
	RunSelected key.Binding
	Cancel      key.Binding
}

// DefaultKeyMap returns the root model's default key bindings.
func DefaultKeyMap() KeyMap {
	return KeyMap{
		Quit:        key.NewBinding(key.WithKeys("ctrl+c", "q"), key.WithHelp("q", "quit")),
		Help:        key.NewBinding(key.WithKeys("?"), key.WithHelp("?", "help")),
		NextScreen:  key.NewBinding(key.WithKeys("tab"), key.WithHelp("tab", "next screen")),
		PrevScreen:  key.NewBinding(key.WithKeys("shift+tab"), key.WithHelp("shift+tab", "prev screen")),
		RunSelected: key.NewBinding(key.WithKeys("r"), key.WithHelp("r", "run selected")),
		Cancel:      key.NewBinding(key.WithKeys("c"), key.WithHelp("c", "cancel run")),
	}
}

// ShortHelp satisfies help.KeyMap.
func (k KeyMap) ShortHelp() []key.Binding {
	return []key.Binding{k.NextScreen, k.RunSelected, k.Cancel, k.Help, k.Quit}
}

// FullHelp satisfies help.KeyMap.
func (k KeyMap) FullHelp() [][]key.Binding {
	return [][]key.Binding{{k.NextScreen, k.PrevScreen}, {k.RunSelected, k.Cancel}, {k.Help, k.Quit}}
}
