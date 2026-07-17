package ui

import (
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/exp/teatest"
)

// TestModelUpdateQuit verifies that the root Model requests a quit command
// in response to the global quit keybindings, without needing a running
// program.
func TestModelUpdateQuit(t *testing.T) {
	tests := []struct {
		name string
		msg  tea.KeyMsg
	}{
		{name: "ctrl+c quits", msg: tea.KeyMsg{Type: tea.KeyCtrlC}},
		{name: "q quits", msg: tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := NewModel()

			_, cmd := m.Update(tt.msg)
			if cmd == nil {
				t.Fatalf("Update() cmd = nil, want tea.Quit")
			}

			msg := cmd()
			if _, ok := msg.(tea.QuitMsg); !ok {
				t.Fatalf("Update() cmd() = %T, want tea.QuitMsg", msg)
			}
		})
	}
}

// TestModelInteractiveQuit drives the root Model through a real tea.Program
// via teatest and asserts the program terminates on ctrl+c.
func TestModelInteractiveQuit(t *testing.T) {
	tm := teatest.NewTestModel(t, NewModel())

	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})

	tm.WaitFinished(t, teatest.WithFinalTimeout(2*time.Second))
}
