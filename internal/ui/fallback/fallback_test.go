package fallback

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/pyshim"
	"github.com/gianluca-v/django-test-tui/internal/runner/textparse"
)

func TestNew_StartsInPromptPhase_Active(t *testing.T) {
	m := New(pyshim.FallbackSignal{Reason: pyshim.FallbackReasonZeroEvents})
	if !m.Active() {
		t.Fatalf("Active() = false, want true immediately after New()")
	}
	if m.Phase() != PhasePrompt {
		t.Fatalf("Phase() = %v, want PhasePrompt", m.Phase())
	}
}

// TestZeroValue_Inactive proves the zero-value Model is safe to
// render/Update and reports inactive -- the same convention runscreen.Model
// and verbose.Model already use.
func TestZeroValue_Inactive(t *testing.T) {
	var m Model
	if m.Active() {
		t.Fatalf("Active() = true for zero-value Model, want false")
	}
	if m.View() == "" {
		t.Fatalf("View() returned empty string for zero-value Model, want a placeholder")
	}
}

// TestView_Prompt_WarnsAboutNonIdempotentReRun proves the confirmation
// prompt's copy actually warns about the two things the design requires:
// the run will execute twice (doubles execution) and tests with side
// effects may not be idempotent.
func TestView_Prompt_WarnsAboutNonIdempotentReRun(t *testing.T) {
	m := New(pyshim.FallbackSignal{Reason: pyshim.FallbackReasonZeroEvents})
	view := m.View()

	for _, want := range []string{"re-run", "idempotent"} {
		if !strings.Contains(strings.ToLower(view), want) {
			t.Errorf("View() = %q, want it to mention %q", view, want)
		}
	}
}

// TestView_Prompt_ShowsReasonAndSignature triangulates the prompt's label
// content against both a labeled signature and the catch-all (no
// signature) case.
func TestView_Prompt_ShowsReasonAndSignature(t *testing.T) {
	tests := []struct {
		name   string
		signal pyshim.FallbackSignal
		want   string
	}{
		{
			name:   "with a matched signature",
			signal: pyshim.FallbackSignal{Reason: pyshim.FallbackReasonZeroEvents, Signature: "shim import failure"},
			want:   "shim import failure",
		},
		{
			name:   "no matched signature -- still shows the reason",
			signal: pyshim.FallbackSignal{Reason: pyshim.FallbackReasonMalformedThreshold},
			want:   pyshim.FallbackReasonMalformedThreshold.String(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			view := New(tt.signal).View()
			if !strings.Contains(view, tt.want) {
				t.Errorf("View() = %q, want it to contain %q", view, tt.want)
			}
		})
	}
}

// TestUpdate_Confirm_EmitsConfirmedMsg / Decline are the Update() table
// tests for the two prompt-phase key outcomes.
func TestUpdate_Confirm_EmitsConfirmedMsg(t *testing.T) {
	m := New(pyshim.FallbackSignal{Reason: pyshim.FallbackReasonStartupTimeout})

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if cmd == nil {
		t.Fatalf("Update('y') returned nil cmd, want one producing ConfirmedMsg")
	}
	if _, ok := cmd().(ConfirmedMsg); !ok {
		t.Fatalf("Update('y') cmd produced %T, want ConfirmedMsg", cmd())
	}
}

func TestUpdate_Decline_EmitsDeclinedMsg(t *testing.T) {
	m := New(pyshim.FallbackSignal{Reason: pyshim.FallbackReasonStartupTimeout})

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if cmd == nil {
		t.Fatalf("Update('n') returned nil cmd, want one producing DeclinedMsg")
	}
	if _, ok := cmd().(DeclinedMsg); !ok {
		t.Fatalf("Update('n') cmd produced %T, want DeclinedMsg", cmd())
	}
}

// TestUpdate_IrrelevantKey_NoCmd triangulates against a key that matches
// neither binding.
func TestUpdate_IrrelevantKey_NoCmd(t *testing.T) {
	m := New(pyshim.FallbackSignal{Reason: pyshim.FallbackReasonStartupTimeout})

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})
	if cmd != nil {
		t.Fatalf("Update('x') cmd = %v, want nil", cmd)
	}
}

// TestUpdate_InactiveModel_IgnoresKeys proves the zero-value (inactive)
// Model never emits Confirmed/Declined -- there is nothing to confirm.
func TestUpdate_InactiveModel_IgnoresKeys(t *testing.T) {
	var m Model
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if cmd != nil {
		t.Fatalf("Update('y') on inactive Model cmd = %v, want nil", cmd)
	}
}

// TestStartRunning_TransitionsPhase_ShowsDegradedIndicator proves the
// running phase's View() surfaces a clear "no live progress" indicator
// (design: "flagged in the UI as degraded mode").
func TestStartRunning_TransitionsPhase_ShowsDegradedIndicator(t *testing.T) {
	m := New(pyshim.FallbackSignal{Reason: pyshim.FallbackReasonZeroEvents}).StartRunning()

	if m.Phase() != PhaseRunning {
		t.Fatalf("Phase() = %v, want PhaseRunning", m.Phase())
	}
	view := strings.ToLower(m.View())
	if !strings.Contains(view, "degraded") {
		t.Errorf("View() = %q, want it to mention degraded mode", view)
	}
	if !strings.Contains(view, "no live progress") && !strings.Contains(view, "no live") {
		t.Errorf("View() = %q, want it to say there is no live progress", view)
	}
}

// TestSetResult_Success_ShowsSummaryCounts proves the summary phase
// actually renders the parsed counts, not just a generic "done" message.
func TestSetResult_Success_ShowsSummaryCounts(t *testing.T) {
	m := New(pyshim.FallbackSignal{Reason: pyshim.FallbackReasonZeroEvents}).StartRunning()
	m = m.SetResult(textparse.Summary{Total: 5, Passed: 3, Failed: 2, OK: false}, nil)

	if m.Phase() != PhaseSummary {
		t.Fatalf("Phase() = %v, want PhaseSummary", m.Phase())
	}
	view := m.View()
	for _, want := range []string{"5", "3", "2"} {
		if !strings.Contains(view, want) {
			t.Errorf("View() = %q, want it to contain %q (from the parsed counts)", view, want)
		}
	}
}

// TestSetResult_ParseError_ShowsErrorNotFabricatedZeroSummary triangulates
// the failure path: a parse error (e.g. the re-run itself never produced a
// report) must be visibly surfaced, not hidden behind an all-zero summary
// that looks like "ran zero tests successfully".
func TestSetResult_ParseError_ShowsErrorNotFabricatedZeroSummary(t *testing.T) {
	m := New(pyshim.FallbackSignal{Reason: pyshim.FallbackReasonZeroEvents}).StartRunning()
	m = m.SetResult(textparse.Summary{}, textparse.ErrSummaryNotFound)

	view := strings.ToLower(m.View())
	if !strings.Contains(view, "error") && !strings.Contains(view, "could not") && !strings.Contains(view, "failed to") {
		t.Errorf("View() = %q, want it to visibly report the parse error", view)
	}
}
