package ui

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/discovery"
)

// Discoverer resolves the current project's test tree. internal/ui depends
// only on this interface, never a concrete discovery implementation --
// see the design's package dependency rule ("UI depends on interfaces,
// not concretes"). cmd/runner wires the concrete discovery pipeline
// (project detection, interpreter resolution, AST scan) into an
// implementation of this interface.
type Discoverer interface {
	Discover() (discovery.Tree, error)
}

// treeDiscoveredMsg is the terminal message produced by discoverCmd: either
// a populated Tree, or an error describing why discovery failed (e.g. no
// Django project found, no interpreter found).
type treeDiscoveredMsg struct {
	tree discovery.Tree
	err  error
}

// discoverCmd runs the injected Discoverer as a tea.Cmd -- discovery does
// real filesystem/subprocess work (project detection, interpreter
// resolution, an AST-scan subprocess), so it must never run inline inside
// Update, per the bubbletea-tui skill's hard rule on long-running work.
func discoverCmd(d Discoverer) tea.Cmd {
	return func() tea.Msg {
		tree, err := d.Discover()
		return treeDiscoveredMsg{tree: tree, err: err}
	}
}
