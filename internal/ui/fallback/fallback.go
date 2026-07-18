// Package fallback implements the fallback confirmation prompt sub-model:
// the modal shown once one of the three fallback triggers fires (see
// design: "Fallback triggers"), warning the user that confirming re-runs
// the suite a second time -- tests with side effects may not be
// idempotent -- before invoking the degraded (no live progress) textparse
// re-run. It is routed by the root ui.Model the same way runscreen/verbose
// already are.
package fallback

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/pyshim"
	"github.com/gianluca-v/django-test-tui/internal/runner/textparse"
)

// Phase is the fallback prompt's own lifecycle, distinct from (and nested
// inside) whatever screen the root ui.Model routes it under.
type Phase int

const (
	// PhasePrompt is the initial state: waiting for the user to confirm or
	// decline the re-run.
	PhasePrompt Phase = iota
	// PhaseRunning is entered once the user confirms: the degraded
	// textparse re-run is in flight, with no live per-test progress (see
	// design: "flagged in the UI as degraded mode").
	PhaseRunning
	// PhaseSummary is the terminal state: the degraded re-run finished
	// (successfully parsed or not) and its result is shown.
	PhaseSummary
)

// KeyMap is the prompt phase's own key bindings.
type KeyMap struct {
	Confirm key.Binding
	Decline key.Binding
}

// DefaultKeyMap returns the fallback prompt's default key bindings.
func DefaultKeyMap() KeyMap {
	return KeyMap{
		Confirm: key.NewBinding(key.WithKeys("y", "enter"), key.WithHelp("y", "confirm re-run")),
		Decline: key.NewBinding(key.WithKeys("n", "esc"), key.WithHelp("n", "stay on current summary")),
	}
}

// ConfirmedMsg is produced by Update when the user confirms the fallback
// re-run at the prompt phase.
type ConfirmedMsg struct{}

// DeclinedMsg is produced by Update when the user declines the fallback
// re-run at the prompt phase.
type DeclinedMsg struct{}

// Model is the fallback confirmation prompt's Bubble Tea sub-model. The
// zero value is inactive and safe to render/Update, the same convention
// runscreen.Model and verbose.Model already use.
type Model struct {
	active bool
	phase  Phase
	signal pyshim.FallbackSignal
	keys   KeyMap

	summary   textparse.Summary
	resultErr error
}

// New builds an active fallback prompt for signal, in PhasePrompt.
func New(signal pyshim.FallbackSignal) Model {
	return Model{active: true, phase: PhasePrompt, signal: signal, keys: DefaultKeyMap()}
}

// Active reports whether this Model represents a live fallback flow (prompt,
// running, or summary) -- false only for the zero value.
func (m Model) Active() bool { return m.active }

// Phase returns the current lifecycle phase.
func (m Model) Phase() Phase { return m.phase }

// Signal returns the FallbackSignal this prompt was opened for.
func (m Model) Signal() pyshim.FallbackSignal { return m.signal }

// StartRunning transitions PhasePrompt -> PhaseRunning (called once the
// root model has dispatched the degraded re-run via the TestRunner
// interface's StartFallback).
func (m Model) StartRunning() Model {
	m.phase = PhaseRunning
	return m
}

// SetResult transitions PhaseRunning -> PhaseSummary, recording either the
// parsed degraded Summary or the error that prevented parsing it (e.g.
// textparse.ErrSummaryNotFound).
func (m Model) SetResult(summary textparse.Summary, err error) Model {
	m.phase = PhaseSummary
	m.summary = summary
	m.resultErr = err
	return m
}

// Update satisfies the sub-model Update contract used by the root ui.Model.
// Only the prompt phase reacts to key input -- the running phase has
// nothing to confirm, and the summary phase's own "go back" affordance is
// owned by the root model (mirroring how verbose.Model's Back key is
// handled by the root model, not verbose itself).
func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	if !m.active || m.phase != PhasePrompt {
		return m, nil
	}

	keyMsg, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}

	switch {
	case key.Matches(keyMsg, m.keys.Confirm):
		return m, func() tea.Msg { return ConfirmedMsg{} }
	case key.Matches(keyMsg, m.keys.Decline):
		return m, func() tea.Msg { return DeclinedMsg{} }
	}
	return m, nil
}

// View renders the fallback prompt, per phase.
func (m Model) View() string {
	if !m.active {
		return "no fallback in progress\n"
	}

	switch m.phase {
	case PhaseRunning:
		return m.runningView()
	case PhaseSummary:
		return m.summaryView()
	default:
		return m.promptView()
	}
}

func (m Model) promptView() string {
	var b strings.Builder
	fmt.Fprintf(&b, "fallback recommended: %s\n", m.signal.Reason.String())
	if m.signal.Signature != "" {
		fmt.Fprintf(&b, "signature: %s\n", m.signal.Signature)
	}
	b.WriteString("\n")
	b.WriteString("re-running the full suite in fallback mode executes it AGAIN --\n")
	b.WriteString("tests with side effects may not be idempotent.\n\n")
	b.WriteString("confirm re-run? (y = confirm, n = stay on the current summary)\n")
	return b.String()
}

func (m Model) runningView() string {
	return "degraded mode -- running fallback re-run, no live progress...\n"
}

func (m Model) summaryView() string {
	if m.resultErr != nil {
		return fmt.Sprintf("degraded mode -- could not parse the fallback re-run's output: %v\n", m.resultErr)
	}

	var b strings.Builder
	b.WriteString("degraded mode summary (no live per-test progress was available):\n\n")
	fmt.Fprintf(&b, "total: %d, passed: %d, failed: %d, errored: %d, skipped: %d, expected failures: %d, unexpected successes: %d\n",
		m.summary.Total, m.summary.Passed, m.summary.Failed, m.summary.Errored, m.summary.Skipped, m.summary.ExpectedFailures, m.summary.UnexpectedSuccesses)

	if len(m.summary.Failures) > 0 {
		b.WriteString("\nfailures:\n")
		for _, f := range m.summary.Failures {
			fmt.Fprintf(&b, "  [%s] %s\n", f.Kind, f.ID)
		}
	}
	return b.String()
}
