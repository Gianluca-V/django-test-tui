// Package installconfirm implements the guided-DB-install confirm screen
// sub-model (spec: guided-db-install/Guided Install Prompt): a single
// static prompt DISPLAYING the exact per-OS privileged command the user
// would need to run to install a missing DB engine (see
// internal/dbinstall.Command), confirmed or declined via a single
// keypress, mirroring internal/ui/profilepicker's list-based, single-
// phase structure.
//
// SECURITY INVARIANT: this package NEVER executes the command it
// displays. View only ever renders text; Update only ever tracks whether
// the user confirmed or declined. Running the printed command (with the
// user's own sudo/UAC privileges) is entirely the user's own action,
// taken outside this program (design: "It only PRINTS/COPIES -- user runs
// it with their own sudo/UAC").
package installconfirm

import (
	"fmt"

	tea "github.com/charmbracelet/bubbletea"
)

// Model is the guided-DB-install confirm screen's Bubble Tea sub-model.
type Model struct {
	command string

	resolved  bool
	confirmed bool
}

// New returns the install-confirm prompt seeded with command -- the exact
// per-OS privileged install command string (see internal/dbinstall.
// Command), already resolved by the composition root before this screen
// is ever shown.
func New(command string) Model {
	return Model{command: command}
}

// Resolved returns the user's confirm/decline decision, or ok=false if
// nothing has been decided yet.
func (m Model) Resolved() (confirmed bool, ok bool) {
	return m.confirmed, m.resolved
}

// Update satisfies the sub-model Update contract used by the root
// ui.Model. "y"/enter confirms; "n"/esc declines; every other key is a
// no-op (spec: "User declines -- graceful abort" is the only other
// terminal outcome besides confirming).
func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	keyMsg, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}

	switch keyMsg.Type {
	case tea.KeyEnter:
		m.resolved = true
		m.confirmed = true
		return m, nil
	case tea.KeyEsc:
		m.resolved = true
		m.confirmed = false
		return m, nil
	}

	switch keyMsg.String() {
	case "y":
		m.resolved = true
		m.confirmed = true
	case "n":
		m.resolved = true
		m.confirmed = false
	}
	return m, nil
}

// View renders the install-confirm screen: the prompt + exact command
// before resolution, or a short terminal message once resolved. It never
// re-shows the command once declined -- there is nothing left to run.
func (m Model) View() string {
	if m.resolved && !m.confirmed {
		return "Guided install aborted -- no command was run. Install the database yourself, then restart.\n"
	}
	if m.resolved && m.confirmed {
		return fmt.Sprintf("Continuing -- remember to run this command yourself:\n\n  %s\n", m.command)
	}
	return fmt.Sprintf(
		"Local database not detected.\n\nRun this command yourself to install it (it will NOT be run for you):\n\n  %s\n\n[y] I'll run it myself, continue   [n] abort\n",
		m.command,
	)
}
