// Command runner is the django-test-tui entrypoint. It wires the root
// Bubble Tea model from internal/ui and starts the program.
package main

import (
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/discovery"
	"github.com/gianluca-v/django-test-tui/internal/ui"
)

// projectDiscoverer implements ui.Discoverer against the real discovery
// pipeline (project detection, interpreter resolution, AST scan). This is
// the wiring the design assigns to cmd/runner: internal/ui depends only on
// the Discoverer interface, never on internal/discovery's concrete API.
type projectDiscoverer struct {
	dir string
}

func (p projectDiscoverer) Discover() (discovery.Tree, error) {
	root, err := discovery.FindProjectRoot(p.dir)
	if err != nil {
		return discovery.Tree{}, err
	}

	interp, err := discovery.InterpreterResolver{}.Resolve(root)
	if err != nil {
		return discovery.Tree{}, err
	}

	return discovery.Scan(interp, root)
}

func main() {
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "django-test-tui:", err)
		os.Exit(1)
	}

	model := ui.NewModel(projectDiscoverer{dir: cwd})
	if _, err := tea.NewProgram(model).Run(); err != nil {
		fmt.Fprintln(os.Stderr, "django-test-tui:", err)
		os.Exit(1)
	}
}
