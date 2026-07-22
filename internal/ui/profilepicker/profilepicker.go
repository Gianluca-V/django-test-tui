// Package profilepicker implements the environment-profile picker screen
// sub-model (spec: profile-picker-ui): a short list of named runner.yaml
// environment profiles (see internal/environment.LoadProfiles), each
// rendered with a summary (interpreter/settings module/provider count),
// confirmed as one profile name threaded back up to the root ui.Model (see
// internal/ui's EnvironmentProfileSelector) and applied to the composition
// root's environment-profile selection before the next run starts. It is
// shown ONLY when 2+ profiles are configured -- mirrors
// internal/ui/enginepicker's list-based, single-phase structure exactly
// (there is nothing to type, only to pick).
package profilepicker

import (
	"fmt"

	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/environment"
)

// choiceItem adapts an environment.Profile into a bubbles/list.Item, with a
// Description summarizing its interpreter/settings/provider count (design:
// "lists the runner.yaml profiles (name + a short summary...)").
type choiceItem struct {
	profile environment.Profile
}

func (i choiceItem) Title() string { return i.profile.Name }

func (i choiceItem) Description() string {
	interp := i.profile.Interpreter.Source
	if interp == "" {
		interp = "(default interpreter)"
	}
	settings := i.profile.SettingsModule
	if settings == "" {
		settings = "(default settings)"
	}
	return fmt.Sprintf("%s | %s | %d provider(s)", interp, settings, len(i.profile.Providers))
}

func (i choiceItem) FilterValue() string { return i.profile.Name }

// Model is the profile picker screen's Bubble Tea sub-model.
type Model struct {
	list      list.Model
	confirmed bool
	choice    string
}

// defaultWidth/defaultHeight give the list a sane size before the first
// real tea.WindowSizeMsg arrives -- matches enginepicker.New's own default
// (see internal/ui/enginepicker).
const (
	defaultWidth  = 80
	defaultHeight = 20
)

// New returns the profile picker seeded with profiles (already-resolved
// environment.Profile values, see environment.LoadProfiles) -- shown only
// when 2+ profiles are configured (spec: profile-picker-ui, "Multiple
// profiles prompt selection"). The composition root decides profile order;
// New does not reorder them.
func New(profiles []environment.Profile) Model {
	items := make([]list.Item, len(profiles))
	for i, p := range profiles {
		items[i] = choiceItem{profile: p}
	}

	l := list.New(items, list.NewDefaultDelegate(), defaultWidth, defaultHeight)
	l.Title = "Multiple environment profiles configured -- pick one for this session"
	l.SetShowStatusBar(false)
	l.SetShowHelp(false)
	l.SetFilteringEnabled(false)

	return Model{list: l}
}

// SetSize resizes the choice list -- called from the root model's
// tea.WindowSizeMsg handler, mirroring enginepicker.Model.SetSize.
func (m Model) SetSize(width, height int) Model {
	m.list.SetSize(width, height)
	return m
}

// Confirmed returns the profile name the user most recently confirmed, or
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
			m.choice = item.profile.Name
		}
		return m, nil
	}

	var cmd tea.Cmd
	m.list, cmd = m.list.Update(keyMsg)
	return m, cmd
}

// View renders the profile picker screen.
func (m Model) View() string {
	return m.list.View()
}
