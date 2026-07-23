package installconfirm

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

const sampleCommand = "sudo apt-get install -y postgresql"

// TestNew_ShowsTheExactCommand_NotResolved covers the initial render
// (spec: guided-db-install/Guided Install Prompt, "Absent + flag on --
// confirm then correct command per OS"): New must display the exact
// command string it was given, and nothing is resolved yet.
func TestNew_ShowsTheExactCommand_NotResolved(t *testing.T) {
	m := New(sampleCommand)

	view := m.View()
	if !strings.Contains(view, sampleCommand) {
		t.Errorf("View() = %q, want it to contain the exact command %q", view, sampleCommand)
	}
	if _, ok := m.Resolved(); ok {
		t.Error("Resolved() ok = true before any key input, want false")
	}
}

// TestUpdate_ConfirmKey_ResolvesConfirmed covers the confirm path: "y" (or
// enter) resolves with confirmed=true, WITHOUT this model itself ever
// running the command -- View only ever renders text (see the package doc
// comment's security invariant).
func TestUpdate_ConfirmKey_ResolvesConfirmed(t *testing.T) {
	tests := []tea.KeyMsg{
		{Type: tea.KeyRunes, Runes: []rune("y")},
		{Type: tea.KeyEnter},
	}

	for _, key := range tests {
		m := New(sampleCommand)
		m, _ = m.Update(key)

		confirmed, ok := m.Resolved()
		if !ok {
			t.Fatalf("key %v: Resolved() ok = false, want true", key)
		}
		if !confirmed {
			t.Errorf("key %v: Resolved() confirmed = false, want true", key)
		}
	}
}

// TestUpdate_DeclineKey_ResolvesDeclined covers the decline path (spec:
// guided-db-install/Guided Install Prompt, "User declines -- graceful
// abort"): "n" (or esc) resolves with confirmed=false.
func TestUpdate_DeclineKey_ResolvesDeclined(t *testing.T) {
	tests := []tea.KeyMsg{
		{Type: tea.KeyRunes, Runes: []rune("n")},
		{Type: tea.KeyEsc},
	}

	for _, key := range tests {
		m := New(sampleCommand)
		m, _ = m.Update(key)

		confirmed, ok := m.Resolved()
		if !ok {
			t.Fatalf("key %v: Resolved() ok = false, want true", key)
		}
		if confirmed {
			t.Errorf("key %v: Resolved() confirmed = true, want false", key)
		}
	}
}

// TestUpdate_OtherKey_StaysUnresolved proves navigation/unrelated keys
// don't accidentally resolve the prompt one way or the other.
func TestUpdate_OtherKey_StaysUnresolved(t *testing.T) {
	m := New(sampleCommand)
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})

	if _, ok := m.Resolved(); ok {
		t.Error("Resolved() ok = true after an unrelated key, want false")
	}
}

// TestView_AfterDecline_ShowsAbortedMessage proves the view surfaces a
// clear abort message once declined (spec: "aborts gracefully with a
// clear message"), distinct from the initial prompt.
func TestView_AfterDecline_ShowsAbortedMessage(t *testing.T) {
	m := New(sampleCommand)
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})

	view := m.View()
	if !strings.Contains(strings.ToLower(view), "abort") {
		t.Errorf("View() after decline = %q, want it to mention aborting", view)
	}
	if strings.Contains(view, sampleCommand) {
		t.Errorf("View() after decline = %q, the command string must not be re-shown once declined (no command was ever run)", view)
	}
}
