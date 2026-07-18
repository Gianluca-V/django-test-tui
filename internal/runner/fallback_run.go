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
type FallbackRun struct {
	done   chan struct{}
	result textparse.Summary
	err    error
}

// Done is closed once the fallback process has exited and its output has
// been parsed (Result() is safe to call once Done() is closed).
func (r *FallbackRun) Done() <-chan struct{} { return r.done }

// Result returns the parsed degraded summary, or the error from either the
// parse (e.g. textparse.ErrSummaryNotFound if the process never produced a
// recognizable report) -- process exit-code errors are deliberately not
// surfaced here: a failing test suite exits non-zero by design, and
// textparse.Parse already extracts what it can regardless of exit code.
func (r *FallbackRun) Result() (textparse.Summary, error) { return r.result, r.err }

// SpawnFallback starts a degraded fallback re-run: pythonExe invoked with
// cfg.FallbackArgs() (no NDJSON --testrunner flag) in dir, with combined
// stdout+stderr captured and parsed once the process exits. ctx cancellation
// kills the direct process (see FallbackRun's doc comment for why this is
// not the full Job-Object/process-group kill Run.Cancel provides).
func SpawnFallback(ctx context.Context, pythonExe, dir string, cfg Config) *FallbackRun {
	r := &FallbackRun{done: make(chan struct{})}

	go func() {
		defer close(r.done)

		cmd := exec.CommandContext(ctx, pythonExe, cfg.FallbackArgs()...)
		cmd.Dir = dir
		cmd.Env = cfg.Env()

		var combined bytes.Buffer
		cmd.Stdout = &combined
		cmd.Stderr = &combined // Django's default TextTestRunner reports to stderr
		_ = cmd.Run()          // non-zero exit is expected on a failing suite; ignore it

		r.result, r.err = textparse.Parse(&combined)
	}()

	return r
}
