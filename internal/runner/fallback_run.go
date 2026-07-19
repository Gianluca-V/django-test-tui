package runner

import (
	"bytes"
	"context"
	"os/exec"

	"github.com/gianluca-v/django-test-tui/internal/runner/textparse"
)

// FallbackRun represents one spawned degraded (fallback) test run: unlike
// Run, it never streams live per-test progress -- the process is captured
// to completion, then the shim-free default Django text output (written by
// Django's TextTestRunner to stderr) is parsed via
// internal/runner/textparse. See design: "Fallback triggers" ->
// "invoking internal/runner/textparse (regex over default text output;
// failures-only, no per-test capture)".
//
// This deliberately does NOT reuse Run's Windows suspend->assign->resume
// choreography (Job Object, suspended-thread resume): the fallback path is
// an explicitly degraded, best-effort re-run the user has already
// confirmed, and plain os/exec.CommandContext is sufficient -- accepted
// trade-off: on Windows, ctx cancellation only kills the direct process,
// not its full descendant tree, unlike Run's Job-Object-based kill.
//
// Cancel closes the fix for the orphaned-process gap flagged by sdd-verify
// (obs #76 WARNING): SpawnFallback derives its own cancelable context
// internally (wrapping whatever ctx the caller passed in), so Cancel is
// always available and always kills the direct spawned process -- even if
// the caller passed context.Background() (as cmd/runner/main.go's
// production wiring does; a single-process kill via context cancellation
// is the accepted scope for this already-degraded path, see design
// deviation #2 -- no Job-Object tree-kill is required here).
type FallbackRun struct {
	done   chan struct{}
	result textparse.Summary
	err    error

	cancelFn context.CancelFunc
}

// Done is closed once the fallback process has exited and its output has
// been parsed (Result() is safe to call once Done() is closed).
func (r *FallbackRun) Done() <-chan struct{} { return r.done }

// Result returns the parsed degraded summary, or the error from either the
// parse (e.g. textparse.ErrSummaryNotFound if the process never produced a
// recognizable report) -- process exit-code errors are deliberately not
// surfaced here: a failing test suite exits non-zero by design, and
// textparse.Parse already extracts what it can regardless of exit code. A
// process killed via Cancel() before producing a recognizable report
// surfaces as textparse.ErrSummaryNotFound, the same as any other
// no-recognizable-output case.
func (r *FallbackRun) Result() (textparse.Summary, error) { return r.result, r.err }

// Cancel kills the spawned fallback process by cancelling FallbackRun's
// internal derived context (see the type's doc comment). It is idempotent
// and safe to call any number of times, including after Done() has already
// closed -- context.CancelFunc is itself documented safe for concurrent and
// repeated calls, so no extra synchronization is needed here. Cancel does
// not wait for Done(); callers observe the confirmed termination signal via
// Done() separately.
func (r *FallbackRun) Cancel() error {
	r.cancelFn()
	return nil
}

// SpawnFallback starts a degraded fallback re-run: pythonExe invoked with
// cfg.FallbackArgs() (no NDJSON --testrunner flag) in dir, with combined
// stdout+stderr captured and parsed once the process exits. SpawnFallback
// derives its own cancelable context from ctx (context.WithCancel) so
// FallbackRun.Cancel is always available regardless of what ctx the caller
// passed -- ctx cancellation (from the caller) or Cancel() (dispatched by
// the caller) both kill the direct process via exec.CommandContext (see
// FallbackRun's doc comment for why this is not the full
// Job-Object/process-group kill Run.Cancel provides).
func SpawnFallback(ctx context.Context, pythonExe, dir string, cfg Config) *FallbackRun {
	cancelCtx, cancel := context.WithCancel(ctx)
	r := &FallbackRun{done: make(chan struct{}), cancelFn: cancel}

	go func() {
		defer close(r.done)
		defer cancel() // release cancelCtx's resources once this run is over, regardless of how it ended

		cmd := exec.CommandContext(cancelCtx, pythonExe, cfg.FallbackArgs()...)
		cmd.Dir = dir
		cmd.Env = cfg.Env()

		var combined bytes.Buffer
		cmd.Stdout = &combined
		cmd.Stderr = &combined // Django's default TextTestRunner reports to stderr; pytest's own reporter writes to stdout
		_ = cmd.Run()          // non-zero exit is expected on a failing suite (or a Cancel()-driven kill); ignore it

		r.result, r.err = cfg.ParseFallback(&combined)
	}()

	return r
}
