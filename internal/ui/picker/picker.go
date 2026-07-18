// Package picker implements the environment picker screen sub-model
// (spec: environment-manager, thin slice): a list of detected Python
// interpreters plus a DJANGO_SETTINGS_MODULE text entry, confirmed as one
// environment.Profile applied to the next test run. It is routed by the
// root ui.Model the same way tree/runscreen/history already are (see
// design: "Screen/navigation" -- the "picker" sub-model it names).
//
// This package never touches environment.Resolver directly -- detecting
// interpreters/settings-module candidates is root-level orchestration
// (see internal/ui's detectEnvironmentCmd), since dispatching a tea.Cmd
// against the injected Resolver requires the reference the root model
// holds, per the design's "UI depends on interfaces, not concretes" rule.
// Model only renders already-detected data and reports the user's
// confirmed selection back up (ConfirmedProfile).
package picker

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/list"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/environment"
)

// phase tracks which step of the picker flow is showing.
type phase int

const (
	phaseInterpreter phase = iota
	phaseSettings
	phaseConfirmed
)

// interpreterItem adapts an environment.Interpreter into a
// bubbles/list.Item.
type interpreterItem struct {
	interp environment.Interpreter
}

func (i interpreterItem) Title() string { return i.interp.Source }

func (i interpreterItem) Description() string {
	if len(i.interp.Args) == 0 {
		return i.interp.Path
	}
	return i.interp.Path + " " + strings.Join(i.interp.Args, " ")
}

func (i interpreterItem) FilterValue() string { return i.Title() }

// Model is the environment picker screen's Bubble Tea sub-model.
type Model struct {
	phase phase

	list  list.Model
	input textinput.Model

	loaded       bool
	detectErr    error
	interpreters []environment.Interpreter

	selectedInterpreter environment.Interpreter

	confirmed        bool
	confirmedProfile environment.Profile
}

// defaultWidth/defaultHeight give the list and input a sane size before
// the first real tea.WindowSizeMsg arrives -- matches history.New's and
// verbose.New's own default (see internal/ui/history, internal/ui/verbose).
const (
	defaultWidth  = 80
	defaultHeight = 20
)

// New returns an empty picker screen, before any detection has ever run
// (View shows a "detecting..." state until the first SetDetected call).
func New() Model {
	l := list.New(nil, list.NewDefaultDelegate(), defaultWidth, defaultHeight)
	l.Title = "Environment: select interpreter"
	l.SetShowStatusBar(false)
	l.SetShowHelp(false)
	l.SetFilteringEnabled(false)

	ti := textinput.New()
	ti.Prompt = "> "
	ti.Placeholder = "DJANGO_SETTINGS_MODULE (leave blank to use the default)"
	ti.CharLimit = 256

	return Model{list: l, input: ti}
}

// SetSize resizes the interpreter list -- called from the root model's
// tea.WindowSizeMsg handler, mirroring history.Model.SetSize.
func (m Model) SetSize(width, height int) Model {
	m.list.SetSize(width, height)
	return m
}

// SetDetected installs a freshly detected interpreter list plus candidate
// DJANGO_SETTINGS_MODULE values (see environment.Resolver), or an error if
// detection failed. Called by the root model when envDetectedMsg arrives.
// Any previously confirmed profile is cleared -- a fresh detection means
// the old confirmation may no longer refer to a still-available
// interpreter.
//
// The empty/one-interpreter fast path (spec: environment-manager): zero
// interpreters surfaces an actionable error-like state instead of an
// unusable empty list; exactly one interpreter has nothing meaningful to
// choose between, so it is auto-selected and the picker jumps straight to
// the settings-module step, pre-filled with the first detected candidate
// (if any).
func (m Model) SetDetected(interpreters []environment.Interpreter, settingsCandidates []string, err error) Model {
	m.loaded = true
	m.detectErr = err
	m.confirmed = false
	m.confirmedProfile = environment.Profile{}
	if err != nil {
		return m
	}

	m.interpreters = interpreters
	items := make([]list.Item, len(interpreters))
	for i, interp := range interpreters {
		items[i] = interpreterItem{interp: interp}
	}
	m.list.SetItems(items)

	prefill := ""
	if len(settingsCandidates) > 0 {
		prefill = settingsCandidates[0]
	}
	m.input.SetValue(prefill)
	m.input.Blur()

	switch len(interpreters) {
	case 1:
		m.selectedInterpreter = interpreters[0]
		m.phase = phaseSettings
		m.input.Focus()
	default:
		m.phase = phaseInterpreter
		m.selectedInterpreter = environment.Interpreter{}
	}
	return m
}

// Editing reports whether the settings-module text input currently has
// focus. The root model uses this to bypass its own global single-letter
// keybindings (q/r/c/f/...) while the user is typing a dotted module path
// that may legitimately contain any of those letters -- see internal/ui's
// tea.KeyMsg handling.
func (m Model) Editing() bool { return m.input.Focused() }

// ConfirmedProfile returns the profile the user most recently confirmed
// (interpreter + settings module), or ok=false if nothing has been
// confirmed since the last SetDetected call.
func (m Model) ConfirmedProfile() (environment.Profile, bool) {
	return m.confirmedProfile, m.confirmed
}

// Update satisfies the sub-model Update contract used by the root
// ui.Model.
func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	keyMsg, isKey := msg.(tea.KeyMsg)
	if !isKey {
		return m.updatePassive(msg)
	}

	switch m.phase {
	case phaseInterpreter:
		return m.updateInterpreterPhase(keyMsg)
	case phaseSettings:
		return m.updateSettingsPhase(keyMsg)
	default:
		return m.updateConfirmedPhase(keyMsg)
	}
}

func (m Model) updatePassive(msg tea.Msg) (Model, tea.Cmd) {
	var cmd tea.Cmd
	switch m.phase {
	case phaseInterpreter:
		m.list, cmd = m.list.Update(msg)
	case phaseSettings:
		m.input, cmd = m.input.Update(msg)
	}
	return m, cmd
}

func (m Model) updateInterpreterPhase(msg tea.KeyMsg) (Model, tea.Cmd) {
	if msg.Type == tea.KeyEnter {
		item, ok := m.list.SelectedItem().(interpreterItem)
		if !ok {
			return m, nil
		}
		m.selectedInterpreter = item.interp
		m.phase = phaseSettings
		m.input.Focus()
		return m, textinput.Blink
	}

	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

func (m Model) updateSettingsPhase(msg tea.KeyMsg) (Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEnter:
		m.confirmed = true
		m.confirmedProfile = environment.Profile{
			Interpreter:    m.selectedInterpreter,
			SettingsModule: strings.TrimSpace(m.input.Value()),
		}
		m.phase = phaseConfirmed
		m.input.Blur()
		return m, nil
	case tea.KeyEsc:
		m.input.Blur()
		if len(m.interpreters) > 1 {
			m.phase = phaseInterpreter
		}
		return m, nil
	}

	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, cmd
}

func (m Model) updateConfirmedPhase(msg tea.KeyMsg) (Model, tea.Cmd) {
	if msg.Type == tea.KeyEsc {
		m.confirmed = false
		m.phase = phaseSettings
		m.input.Focus()
		return m, textinput.Blink
	}
	return m, nil
}

// View renders the environment picker screen.
func (m Model) View() string {
	switch {
	case !m.loaded:
		return "detecting environment...\n"
	case m.detectErr != nil:
		return fmt.Sprintf("could not detect environment: %v\n", m.detectErr)
	}

	switch m.phase {
	case phaseInterpreter:
		if len(m.interpreters) == 0 {
			return "no Python interpreter found -- see the run screen for how discovery resolves one\n"
		}
		return m.list.View()
	case phaseSettings:
		return fmt.Sprintf(
			"interpreter: %s (%s)\n\nDJANGO_SETTINGS_MODULE:\n%s\n\n(enter to confirm, esc to go back)\n",
			m.selectedInterpreter.Source, m.selectedInterpreter.Path, m.input.View(),
		)
	default: // phaseConfirmed
		settings := m.confirmedProfile.SettingsModule
		if settings == "" {
			settings = "(default)"
		}
		return fmt.Sprintf(
			"environment confirmed: %s -- %s\n\napplies to the next run (esc to change)\n",
			m.confirmedProfile.Interpreter.Source, settings,
		)
	}
}
