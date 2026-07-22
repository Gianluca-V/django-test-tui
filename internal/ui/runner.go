package ui

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/environment"
	"github.com/gianluca-v/django-test-tui/internal/pyshim"
	"github.com/gianluca-v/django-test-tui/internal/runner/textparse"
)

// RunHandle is the live handle to one spawned test run: a stream of
// decoded NDJSON events, a done-signal closed once the run's reader
// goroutines have exited, cancellation, and a Fallback() channel that
// delivers at most one pyshim.FallbackSignal if one of the three fallback
// triggers fires (see design: "Fallback triggers"). internal/runner.Run
// satisfies this interface structurally -- internal/ui never imports
// internal/runner directly (design: package layout, "UI depends on
// interfaces, not concretes"); cmd/runner adapts the real spawn pipeline
// into this interface.
type RunHandle interface {
	Events() <-chan pyshim.Event
	Done() <-chan struct{}
	Cancel() error
	Fallback() <-chan pyshim.FallbackSignal
}

// FallbackHandle is the live handle to one spawned degraded (fallback)
// re-run: unlike RunHandle, it never streams live events -- Done() closes
// once the process has exited and its output has been parsed, and Result()
// then returns the parsed textparse.Summary (or the error that prevented
// parsing it). Cancel kills the spawned process (mirrors RunHandle.Cancel;
// see internal/runner.FallbackRun.Cancel for why this is a single-process
// kill rather than the full Job-Object tree-kill Run.Cancel provides --
// closes the orphaned-process gap flagged by sdd-verify, obs #76 WARNING).
// internal/runner.FallbackRun satisfies this interface structurally, the
// same way *runner.Run satisfies RunHandle.
//
// textparse.Summary is a self-contained, OS-call-free data DTO (no
// behavior to fake), the same category of leaf value type as pyshim.Event
// -- internal/ui depending on it directly does not pull in
// internal/runner's concrete spawn implementation.
type FallbackHandle interface {
	Done() <-chan struct{}
	Result() (textparse.Summary, error)
	Cancel() error
}

// SetupReporter is optionally implemented by a RunHandle in addition to its
// required methods: *orchestration.Run implements it once one or more
// environment providers are configured for the active profile (PR5's
// profile picker -- see internal/orchestration.SetupReporter). This is a
// locally-declared structural mirror, not an import of
// internal/orchestration -- Go interfaces are satisfied structurally across
// packages, so internal/ui can check for this optional capability without
// depending on internal/orchestration's concrete types (design: "UI depends
// on interfaces, not concretes"). A RunHandle that does not implement it
// (every existing fake, and the plain non-pipeline runner.Spawn path) simply
// fails the type assertion -- SetupError is never called, and no run-screen
// label is ever shown.
type SetupReporter interface {
	SetupError() error
}

// TestRunner starts a new test run for the given dotted-path selection (an
// empty selection means "run everything", matching
// internal/runner.Config.Selection's own contract) using profile (the
// zero value means "no explicit environment selection -- auto-detect", see
// environment.Profile), and separately starts a degraded fallback re-run
// once the user has confirmed one (see internal/ui/fallback). internal/ui
// depends only on this interface; cmd/runner wires the real discovery +
// spawn pipeline into it, tests use a fake.
type TestRunner interface {
	Start(selection []string, profile environment.Profile) (RunHandle, error)
	StartFallback(selection []string, profile environment.Profile) (FallbackHandle, error)
}

// runStartedMsg is the terminal message produced by startRunCmd: either a
// live RunHandle for the just-spawned run, or an error describing why the
// run could not be started (e.g. no interpreter found, shim extraction
// failed). profile is carried forward unchanged from the dispatch-time
// argument (not re-read from the root model's current selection at
// receipt time) so a confirmed fallback re-run replays the exact
// environment the original run used, even if the user has since changed
// the picker's selection.
type runStartedMsg struct {
	gen       int
	selection []string
	profile   environment.Profile
	handle    RunHandle
	err       error
}

// startRunCmd runs the injected TestRunner as a tea.Cmd -- starting a run
// spawns a real subprocess, so it must never run inline inside Update, per
// the bubbletea-tui skill's hard rule on long-running work.
func startRunCmd(r TestRunner, selection []string, profile environment.Profile, gen int) tea.Cmd {
	return func() tea.Msg {
		handle, err := r.Start(selection, profile)
		return runStartedMsg{gen: gen, selection: selection, profile: profile, handle: handle, err: err}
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

// fallbackSignalMsg is produced by waitForFallback when one of the three
// fallback triggers fires for the run identified by gen (see design:
// "Fallback triggers").
type fallbackSignalMsg struct {
	gen    int
	signal pyshim.FallbackSignal
}

// waitForFallback blocks (in its own tea.Cmd goroutine) until handle
// either delivers a fallback signal or reaches Done() without ever
// triggering one. It is a one-shot wait, not a self-reissuing streaming
// Cmd like WaitForEvents -- a run fires at most one fallback signal ever.
//
// The nested select after <-h.Done() exists because a trigger's send onto
// Fallback() always happens-before Done() closes (both fallback-triggering
// reader goroutines call triggerFallback before their own wg.Done()), so if
// Done() "wins" the outer select's race against an already-buffered
// fallback value, this non-blocking follow-up check still finds it instead
// of silently dropping it.
func waitForFallback(handle RunHandle, gen int) tea.Cmd {
	return func() tea.Msg {
		select {
		case sig := <-handle.Fallback():
			return fallbackSignalMsg{gen: gen, signal: sig}
		case <-handle.Done():
			select {
			case sig := <-handle.Fallback():
				return fallbackSignalMsg{gen: gen, signal: sig}
			default:
				return nil
			}
		}
	}
}

// fallbackResultMsg is produced by waitForFallbackResult once the degraded
// re-run (identified by gen) has finished and its output has been parsed
// (or failed to parse).
type fallbackResultMsg struct {
	gen     int
	summary textparse.Summary
	err     error
}

// fallbackStartedMsg is produced immediately once StartFallback has spawned
// (or failed to spawn) the degraded re-run. Split out from the terminal
// fallbackResultMsg -- mirroring runStartedMsg's own "start immediately,
// stream/wait separately" pattern -- specifically so the root Model gets a
// chance to retain the live FallbackHandle and dispatch Cancel() on it if
// the user quits while the run is still in fallback.PhaseRunning (closes
// the orphaned-process gap flagged by sdd-verify, obs #76 WARNING).
type fallbackStartedMsg struct {
	gen    int
	handle FallbackHandle
	err    error
}

// startFallbackRunCmd issues the degraded fallback re-run through the
// injected TestRunner and returns as soon as it has started (or failed to
// start) -- it deliberately does NOT block waiting for completion; see
// waitForFallbackResult for the follow-up wait. profile is the original
// run's profile (see runStartedMsg), reused unchanged for the re-run.
func startFallbackRunCmd(r TestRunner, selection []string, profile environment.Profile, gen int) tea.Cmd {
	return func() tea.Msg {
		handle, err := r.StartFallback(selection, profile)
		return fallbackStartedMsg{gen: gen, handle: handle, err: err}
	}
}

// waitForFallbackResult blocks (inside its own tea.Cmd goroutine) until
// handle reaches Done(), then returns its parsed result as
// fallbackResultMsg -- the fallback path has no live progress to stream, so
// there is nothing useful to report before the single terminal result.
func waitForFallbackResult(handle FallbackHandle, gen int) tea.Cmd {
	return func() tea.Msg {
		<-handle.Done()
		summary, err := handle.Result()
		return fallbackResultMsg{gen: gen, summary: summary, err: err}
	}
}

// cancelFallbackCmd dispatches Cancel() on handle as a tea.Cmd -- mirrors
// cancelRunCmd: cancellation may involve a real OS call (killing the
// spawned process), so it must never run inline inside Update. Dispatched
// when the user quits while a confirmed fallback re-run is still in
// fallback.PhaseRunning, to avoid orphaning the spawned process.
func cancelFallbackCmd(handle FallbackHandle) tea.Cmd {
	return func() tea.Msg {
		_ = handle.Cancel()
		return nil
	}
}
