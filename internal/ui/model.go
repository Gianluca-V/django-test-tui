// Package ui implements the root Bubble Tea model for the django-test-tui
// runner. It composes the discovery, run, verbose, and history screens
// behind a single Elm-architecture Model/Update/View.
package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/help"
	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/discovery"
	"github.com/gianluca-v/django-test-tui/internal/ui/tree"
)

// Screen identifies which top-level screen is currently active. The root
// Model routes tea.Msg to the active screen's sub-model only -- per the
// design's screen/navigation architecture, other screens' state is
// retained untouched while inactive.
type Screen int

const (
	ScreenDiscovery Screen = iota
	ScreenRun
	ScreenVerbose
)

// next cycles forward: discovery -> run -> verbose -> discovery.
func (s Screen) next() Screen {
	switch s {
	case ScreenDiscovery:
		return ScreenRun
	case ScreenRun:
		return ScreenVerbose
	default:
		return ScreenDiscovery
	}
}

// prev cycles backward: discovery -> verbose -> run -> discovery.
func (s Screen) prev() Screen {
	switch s {
	case ScreenDiscovery:
		return ScreenVerbose
	case ScreenVerbose:
		return ScreenRun
	default:
		return ScreenDiscovery
	}
}

func (s Screen) label() string {
	switch s {
	case ScreenDiscovery:
		return "Discovery"
	case ScreenRun:
		return "Run"
	case ScreenVerbose:
		return "Verbose"
	default:
		return "?"
	}
}

// discoveryState tracks the lifecycle of the initial discovery.Cmd: it
// starts Loading, and settles into Ready (tree populated) or Error (an
// actionable message is shown instead of a crash -- spec: test-discovery,
// "No project found").
type discoveryState int

const (
	discoveryLoading discoveryState = iota
	discoveryReady
	discoveryError
)

// chromeLines is the number of non-tree lines the root View renders around
// the active screen's body (tab bar + blank line + blank line + help
// footer). It is subtracted from the terminal height when sizing the tree
// component's visible window, so the tree's own window truly matches what
// fits on screen.
const chromeLines = 4

// Model is the root Bubble Tea model. It currently composes the discovery
// screen's tree component; run/verbose are placeholders until later
// phases wire live results and verbose output.
type Model struct {
	screen Screen
	keys   KeyMap
	help   help.Model

	discoverer     Discoverer
	discoveryState discoveryState
	discoveryErr   error

	tree tree.Model

	width, height int
}

// NewModel constructs the root Model in its initial state. d is used by
// Init to kick off the initial discovery run; a nil d simply skips
// discovery (Init returns nil), which is only expected in tests that don't
// exercise the discovery flow.
func NewModel(d Discoverer) Model {
	return Model{
		screen:         ScreenDiscovery,
		keys:           DefaultKeyMap(),
		help:           help.New(),
		discoverer:     d,
		discoveryState: discoveryLoading,
		// A zero-value discovery.Tree gives the Model a valid (if empty)
		// tree.Model before the first discoverCmd result arrives.
		tree: tree.New(discovery.Tree{}, defaultTreeHeight),
	}
}

const defaultTreeHeight = 20

// Init satisfies tea.Model: it kicks off the initial discovery run as a
// tea.Cmd (never inline -- discovery does real filesystem/subprocess
// work).
func (m Model) Init() tea.Cmd {
	if m.discoverer == nil {
		return nil
	}
	return discoverCmd(m.discoverer)
}

// Update satisfies tea.Model. Global quit/help/screen-cycling keys are
// handled here, before any routing to sub-models, per the bubbletea-tui
// skill's root-Model contract.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.help.Width = msg.Width
		m.tree = m.tree.SetHeight(treeViewHeight(msg.Height))
		return m, nil

	case treeDiscoveredMsg:
		if msg.err != nil {
			m.discoveryState = discoveryError
			m.discoveryErr = msg.err
			return m, nil
		}
		m.discoveryState = discoveryReady
		m.tree = tree.New(msg.tree, treeViewHeight(m.height))
		return m, nil

	case tea.KeyMsg:
		switch {
		case key.Matches(msg, m.keys.Quit):
			return m, tea.Quit
		case key.Matches(msg, m.keys.Help):
			m.help.ShowAll = !m.help.ShowAll
			return m, nil
		case key.Matches(msg, m.keys.NextScreen):
			m.screen = m.screen.next()
			return m, nil
		case key.Matches(msg, m.keys.PrevScreen):
			m.screen = m.screen.prev()
			return m, nil
		}

		if m.screen == ScreenDiscovery && m.discoveryState == discoveryReady {
			var cmd tea.Cmd
			m.tree, cmd = m.tree.Update(msg)
			return m, cmd
		}
		return m, nil
	}

	return m, nil
}

// treeViewHeight derives the tree component's visible window height from
// the terminal height, reserving chromeLines for the tab bar/help footer.
// It never returns less than 1.
func treeViewHeight(termHeight int) int {
	h := termHeight - chromeLines
	if h < 1 {
		return 1
	}
	return h
}

// View satisfies tea.Model.
func (m Model) View() string {
	var b strings.Builder

	b.WriteString(m.tabBar())
	b.WriteString("\n\n")
	b.WriteString(m.screenBody())
	b.WriteString("\n")
	b.WriteString(m.help.View(m.keys))

	return b.String()
}

func (m Model) tabBar() string {
	screens := []Screen{ScreenDiscovery, ScreenRun, ScreenVerbose}
	labels := make([]string, 0, len(screens))
	for _, s := range screens {
		if s == m.screen {
			labels = append(labels, "["+s.label()+"]")
		} else {
			labels = append(labels, " "+s.label()+" ")
		}
	}
	return strings.Join(labels, " ")
}

func (m Model) screenBody() string {
	switch m.screen {
	case ScreenDiscovery:
		return m.discoveryView()
	case ScreenRun:
		return "run screen (placeholder -- wired in a later phase)\n"
	case ScreenVerbose:
		return "verbose screen (placeholder -- wired in a later phase)\n"
	default:
		return ""
	}
}

func (m Model) discoveryView() string {
	switch m.discoveryState {
	case discoveryLoading:
		return "discovering tests...\n"
	case discoveryError:
		return fmt.Sprintf("could not discover tests: %v\n\npress q to quit\n", m.discoveryErr)
	default:
		return m.tree.View()
	}
}
