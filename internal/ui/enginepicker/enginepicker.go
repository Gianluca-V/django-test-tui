// Package enginepicker implements the engine picker screen sub-model
// (spec: engine-selection, "Coexistence prompt"): a short list of
// candidate engine names ("django"/"pytest"), confirmed as one choice
// threaded back up to the root ui.Model (see internal/ui's EngineSelector)
// and applied to the composition root's engine selection before discovery
// ever runs. It is shown ONLY on a genuine manage.py+pytest-config
// coexistence -- mirrors internal/ui/picker's list-based structure, but
// has no second (text-input) phase since there is nothing to type.
package enginepicker

import (
	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"
)

// choiceItem adapts a plain engine name string into a bubbles/list.Item.
type choiceItem struct {
	name string
}

func (i choiceItem) Title() string       { return i.name }
func (i choiceItem) Description() string { return "" }
func (i choiceItem) FilterValue() string { return i.name }

// Model is the engine picker screen's Bubble Tea sub-model.
type Model struct {
	list      list.Model
	confirmed bool
	choice    string
}

// defaultWidth/defaultHeight give the list a sane size before the first
// real tea.WindowSizeMsg arrives -- matches picker.New's own default (see
// internal/ui/picker).
const (
	defaultWidth  = 80
	defaultHeight = 20
)

// New returns the engine picker seeded with choices (engine names, e.g.
// []string{"django", "pytest"}) -- shown only on genuine coexistence
// (spec: engine-selection, "Coexistence prompt"). The composition root
// (cmd/runner) decides the choice order; New does not reorder them.
func New(choices []string) Model {
	items := make([]list.Item, len(choices))
	for i, c := range choices {
		items[i] = choiceItem{name: c}
	}

	l := list.New(items, list.NewDefaultDelegate(), defaultWidth, defaultHeight)
	l.Title = "Both Django and pytest were detected -- pick an engine for this session"
	l.SetShowStatusBar(false)
	l.SetShowHelp(false)
	l.SetFilteringEnabled(false)

	return Model{list: l}
}

// SetSize resizes the choice list -- called from the root model's
// tea.WindowSizeMsg handler, mirroring picker.Model.SetSize.
func (m Model) SetSize(width, height int) Model {
	m.list.SetSize(width, height)
	return m
}

// Confirmed returns the engine name the user most recently confirmed, or
// ok=false if nothing has been confirmed yet.
func (m Model) Confirmed() (string, bool) {
	return m.choice, m.confirmed
}

// Update satisfies the sub-model Update contract used by the root
// ui.Model.
func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	keyMsg, isKey := msg.(tea.KeyMsg)
	if !isKey {
		var cmd tea.Cmd
		m.list, cmd = m.list.Update(msg)
		return m, cmd
	}

	if keyMsg.Type == tea.KeyEnter {
		if item, ok := m.list.SelectedItem().(choiceItem); ok {
			m.confirmed = true
			m.choice = item.name
		}
		return m, nil
	}

	var cmd tea.Cmd
	m.list, cmd = m.list.Update(keyMsg)
	return m, cmd
}

// View renders the engine picker screen.
func (m Model) View() string {
	return m.list.View()
}
