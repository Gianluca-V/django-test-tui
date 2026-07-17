// Command runner is the django-test-tui entrypoint. It wires the root
// Bubble Tea model from internal/ui and starts the program.
package main

import (
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/ui"
)

func main() {
	if _, err := tea.NewProgram(ui.NewModel()).Run(); err != nil {
		fmt.Fprintln(os.Stderr, "django-test-tui:", err)
		os.Exit(1)
	}
}
