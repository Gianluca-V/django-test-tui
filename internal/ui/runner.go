package ui

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/environment"
	"github.com/gianluca-v/django-test-tui/internal/pyshim"
	"github.com/gianluca-v/django-test-tui/internal/runner/textparse"
	"github.com/gianluca-v/django-test-tui/internal/ui/coverage"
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

// StderrSnapshotter is optionally implemented by a RunHandle to expose the
// captured tail of the spawned process's stderr. *runner.Run implements it
// (StderrSnapshot). The root model uses it to surface the process's error
// output when a run ends INCOMPLETE (the process exited before emitting
// run_end -- a Django boot/collection/DB error, a crash), so the user sees
// the actual traceback instead of only the bare "incomplete run" message.
// A RunHandle that does not implement it (every fake, or a pipeline handle
// that does not forward it) simply fails the type assertion and no stderr is
// shown -- exactly the pre-existing behavior.
type StderrSnapshotter interface {
	StderrSnapshot() []byte
}

// CoverageReport is the project-scoped line-coverage result the Coverage panel
// renders, delivered once (asynchronously) after a coverage-enabled run
// finishes. Err is set if measurement or parsing failed (e.g. the `coverage`
// package is not installed in the target environment) -- the panel then shows
// that reason instead of numbers, never a crash. It is a self-contained leaf
// DTO (no behavior), so internal/ui depending on it pulls in no concrete spawn
// implementation -- the same category as pyshim.Event / textparse.Summary.
type CoverageReport struct {
	TotalPercent float64
	Files        []CoverageFileRow
	Err          error
}

// CoverageFileRow is one file's coverage line in the panel.
type CoverageFileRow struct {
	Path         string
	Percent      float64
	Statements   int
	MissingLines int
}

// CoverageReporter is optionally implemented by a RunHandle that measures
// coverage: Coverage() returns a channel delivering exactly one CoverageReport
// once the run has finished and the post-run `coverage json` has been parsed,
// then closed. A RunHandle that does not implement it (every fake, and every
// non-coverage run) simply fails the type assertion -- no Coverage panel data
// is ever requested. Locally declared (structural satisfaction) so internal/ui
// depends on no concrete coverage implementation.
type CoverageReporter interface {
	Coverage() <-chan CoverageReport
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
	// seed is the set of ids the run screen should pre-seed as Pending rows.
	// It is usually equal to selection, but differs for a "run all" (the
	// selection is coarse root-module labels the engine loads, while the run
	// screen must seed NOTHING and let per-test rows stream in as events
	// arrive -- seeding a module id would leave an orphan Pending row the
	// per-method events never resolve). A nil seed means "default to
	// selection", so the many test constructors that set only selection keep
	// their pre-seeded rows unchanged.
	seed    []string
	profile environment.Profile
	handle  RunHandle
	err     error
}

// startRunCmd runs the injected TestRunner as a tea.Cmd -- starting a run
// spawns a real subprocess, so it must never run inline inside Update, per
// the bubbletea-tui skill's hard rule on long-running work. selection is
// what the engine runs; seed is what the run screen pre-seeds (see
// runStartedMsg.seed) -- pass a nil seed to default it to selection.
func startRunCmd(r TestRunner, selection, seed []string, profile environment.Profile, gen int) tea.Cmd {
	return func() tea.Msg {
		handle, err := r.Start(selection, profile)
		return runStartedMsg{gen: gen, selection: selection, seed: seed, profile: profile, handle: handle, err: err}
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

// coverageReadyMsg is produced by waitForCoverage once a coverage-enabled
// run (identified by gen) has finished and its post-run `coverage json` has
// been parsed (or failed). gen guards against a superseded run's report
// landing on a newer run.
type coverageReadyMsg struct {
	gen    int
	report CoverageReport
}

// waitForCoverage blocks (in its own tea.Cmd goroutine) on the reporter's
// one-shot Coverage() channel, delivering the parsed report as a
// coverageReadyMsg. A closed channel with no value (the reporter chose not to
// send -- should not happen, but is handled) yields nil so no msg is emitted.
func waitForCoverage(reporter CoverageReporter, gen int) tea.Cmd {
	return func() tea.Msg {
		report, ok := <-reporter.Coverage()
		if !ok {
			return nil
		}
		return coverageReadyMsg{gen: gen, report: report}
	}
}

// toCoverageRows converts the transport DTO's per-file rows into the coverage
// sub-model's own FileRow type (the coverage package cannot import internal/ui,
// which imports it -- so the root model does the translation).
func toCoverageRows(files []CoverageFileRow) []coverage.FileRow {
	if len(files) == 0 {
		return nil
	}
	out := make([]coverage.FileRow, len(files))
	for i, f := range files {
		out[i] = coverage.FileRow{
			Path:         f.Path,
			Percent:      f.Percent,
			Statements:   f.Statements,
			MissingLines: f.MissingLines,
		}
	}
	return out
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
