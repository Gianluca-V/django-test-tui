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

	// OpenDetail (only on ScreenRun) opens the verbose detail pane for the
	// currently-selected run-screen row. Back (only on ScreenVerbose, and
	// only when the verbose screen isn't mid-search) returns to ScreenRun.
	// RerunFailed (only on ScreenRun, only once the run has reached a
	// terminal state) re-runs the previous run's failed/errored/
	// unexpected_success set as a new run. RerunSelected is its
	// any-outcome counterpart: it re-runs just the test under the cursor,
	// green ones included, without a trip back to the discovery tree.
	OpenDetail    key.Binding
	Back          key.Binding
	RerunFailed   key.Binding
	RerunSelected key.Binding

	// Copy yanks the current context's plain text (an incomplete run's
	// captured stderr, or the open verbose detail) to the system clipboard
	// via OSC52 -- so the user can copy just that content instead of
	// selecting the whole terminal (works over SSH).
	Copy key.Binding
}

// DefaultKeyMap returns the root model's default key bindings.
func DefaultKeyMap() KeyMap {
	return KeyMap{
		Quit:        key.NewBinding(key.WithKeys("ctrl+c", "q"), key.WithHelp("q", "quit")),
		Help:        key.NewBinding(key.WithKeys("?"), key.WithHelp("?", "help")),
		NextScreen:  key.NewBinding(key.WithKeys("tab"), key.WithHelp("tab", "next panel")),
		PrevScreen:  key.NewBinding(key.WithKeys("shift+tab"), key.WithHelp("shift+tab", "prev panel")),
		RunSelected: key.NewBinding(key.WithKeys("r"), key.WithHelp("r", "run selected")),
		Cancel:      key.NewBinding(key.WithKeys("c"), key.WithHelp("c", "cancel run")),
		OpenDetail:  key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "open detail")),
		Back:        key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "back")),
		RerunFailed: key.NewBinding(key.WithKeys("f"), key.WithHelp("f", "rerun failed")),
		// The key the terminal actually delivers is "R"; the help string
		// spells out how to type it, since a bare capital reads as ambiguous.
		RerunSelected: key.NewBinding(
			key.WithKeys("R"), key.WithHelp("shift+r", "rerun this test"),
		),
		Copy: key.NewBinding(key.WithKeys("y"), key.WithHelp("y", "copy output")),
	}
}

// ShortHelp satisfies help.KeyMap.
func (k KeyMap) ShortHelp() []key.Binding {
	return []key.Binding{k.NextScreen, k.RunSelected, k.Cancel, k.Copy, k.Help, k.Quit}
}

// FullHelp satisfies help.KeyMap.
func (k KeyMap) FullHelp() [][]key.Binding {
	return [][]key.Binding{
		{k.NextScreen, k.PrevScreen},
		{k.RunSelected, k.Cancel},
		{k.OpenDetail, k.RerunFailed, k.RerunSelected, k.Back},
		{k.Help, k.Quit},
	}
}
