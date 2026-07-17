package ui

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/pyshim"
)

// RunHandle is the live handle to one spawned test run: a stream of
// decoded NDJSON events, a done-signal closed once the run's reader
// goroutines have exited, and cancellation. internal/runner.Run satisfies
// this interface structurally -- internal/ui never imports internal/runner
// directly (design: package layout, "UI depends on interfaces, not
// concretes"); cmd/runner adapts the real spawn pipeline into this
// interface.
type RunHandle interface {
	Events() <-chan pyshim.Event
	Done() <-chan struct{}
	Cancel() error
}

// TestRunner starts a new test run for the given dotted-path selection (an
// empty selection means "run everything", matching
// internal/runner.Config.Selection's own contract). internal/ui depends
// only on this interface; cmd/runner wires the real discovery + spawn
// pipeline into it, tests use a fake.
type TestRunner interface {
	Start(selection []string) (RunHandle, error)
}

// runStartedMsg is the terminal message produced by startRunCmd: either a
// live RunHandle for the just-spawned run, or an error describing why the
// run could not be started (e.g. no interpreter found, shim extraction
// failed).
type runStartedMsg struct {
	gen       int
	selection []string
	handle    RunHandle
	err       error
}

// startRunCmd runs the injected TestRunner as a tea.Cmd -- starting a run
// spawns a real subprocess, so it must never run inline inside Update, per
// the bubbletea-tui skill's hard rule on long-running work.
func startRunCmd(r TestRunner, selection []string, gen int) tea.Cmd {
	return func() tea.Msg {
		handle, err := r.Start(selection)
		return runStartedMsg{gen: gen, selection: selection, handle: handle, err: err}
	}
}

// cancelRunCmd dispatches Cancel() on handle as a tea.Cmd -- cancellation
// may involve a real OS call (killing a process tree), so it must never
// run inline inside Update. The result is intentionally not observed as a
// tea.Msg: the run's own terminal EventBatchMsg (Closed: true) is what
// actually drives the run screen's state transition to cancelled.
func cancelRunCmd(handle RunHandle) tea.Cmd {
	return func() tea.Msg {
		_ = handle.Cancel()
		return nil
	}
}
