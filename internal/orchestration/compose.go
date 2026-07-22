package orchestration

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// defaultDownTimeout is the compose "down" grace period used when
// ComposeProvider.DownTimeout is unset (scope decision: 20s, comfortably
// under the pipeline's 30s per-provider teardown backstop -- see
// pipeline.go's defaultTeardownTimeout).
const defaultDownTimeout = 20 * time.Second

// daemonProbeTimeout bounds the "docker info" liveness check run before
// every Setup attempts "up", so a hung/unreachable daemon fails fast with a
// clear error instead of the pipeline's own setup-failure path timing out
// indefinitely.
const daemonProbeTimeout = 10 * time.Second

// defaultWaitTimeout bounds `up --wait` when ComposeProvider.WaitTimeout is
// unset, so a service that never reports healthy cannot hang Setup (and
// therefore the whole pipeline) indefinitely. 120s comfortably covers a
// typical image pull plus a slow-starting healthcheck while still being a
// real backstop, not an unbounded wait.
const defaultWaitTimeout = 120 * time.Second

// psProbeTimeout bounds each individual `docker compose ps -a -q` poll call
// issued by detachedDown while confirming self-clean actually removed every
// container.
const psProbeTimeout = 10 * time.Second

// dockerRunner invokes the docker CLI with the given args and returns its
// error (non-zero exit or a context-driven failure). It is an injectable
// seam: production code uses execDockerRunner; tests inject a fake that
// records argv and scripts return values, so the daemon-probe -> up ->
// self-clean control flow is unit-testable without a real Docker daemon
// (spec: "Provider logic is testable without a Docker daemon").
type dockerRunner func(ctx context.Context, args ...string) error

// execDockerRunner is the default dockerRunner: it shells out to the real
// docker CLI. It mirrors command.go's runOne -- no timeout wrapping here
// (callers apply their own bounded/detached contexts) and output is
// deliberately NOT captured (Stdout/Stderr left nil), for the same reason
// runOne documents: capturing output requires a pipe that a killed child
// (or, on Windows, an orphaned shell-spawned grandchild) can leave Wait()
// blocked on forever. Skipping capture avoids that hazard entirely.
func execDockerRunner(ctx context.Context, args ...string) error {
	cmd := exec.CommandContext(ctx, "docker", args...)
	return cmd.Run()
}

// dockerOutputRunner invokes the docker CLI and returns its captured
// stdout. Unlike dockerRunner, this DOES capture output -- it exists only
// for short-lived, read-only, always-exiting queries (currently just
// `compose ps -a -q`), where the pipe-hang hazard execDockerRunner's doc
// comment describes does not apply: `ps` is not a long-lived process that
// self-clean might need to kill mid-flight, it runs to completion and
// exits on its own. It is an injectable seam so detachedDown's poll loop
// is unit-testable with a fake CLI.
type dockerOutputRunner func(ctx context.Context, args ...string) (string, error)

// execDockerOutputRunner is the default dockerOutputRunner: it shells out
// to the real docker CLI and captures stdout.
func execDockerOutputRunner(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", args...)
	out, err := cmd.Output()
	return string(out), err
}

// ComposeProvider is a Provider that brings up (Setup) and tears down
// (Teardown) a Docker Compose project. It satisfies orchestration.Provider
// unchanged (design: "ONE leaf... dropping into Pipeline.Providers").
type ComposeProvider struct {
	// NameStr is returned verbatim by Name().
	NameStr string
	// ComposeFile is the path passed to `docker compose -f`.
	ComposeFile string
	// Project is the optional `docker compose -p` project name. Empty lets
	// compose derive its default (directory-name-based) project name.
	Project string
	// Services is an optional subset of service names to start. Empty
	// starts every service defined in the compose file (spec: "Setup with
	// no service subset").
	Services []string
	// WaitTimeout, if non-zero, is passed as `--wait-timeout <seconds>` to
	// `up`, bounding how long compose waits for healthchecked services to
	// report healthy.
	WaitTimeout time.Duration
	// DownTimeout, if non-zero, is passed as `--timeout <seconds>` to
	// `down` (both on Teardown and on Setup's own self-clean). Zero uses
	// defaultDownTimeout.
	DownTimeout time.Duration

	// run is the injectable dockerRunner seam. nil selects
	// execDockerRunner (the real docker CLI).
	run dockerRunner
	// psRun is the injectable dockerOutputRunner seam used only by
	// detachedDown's poll loop. nil selects execDockerOutputRunner (the
	// real docker CLI).
	psRun dockerOutputRunner
}

// Name returns NameStr.
func (p *ComposeProvider) Name() string { return p.NameStr }

// runner returns the configured dockerRunner, defaulting to the real
// docker CLI when none was injected.
func (p *ComposeProvider) runner() dockerRunner {
	if p.run != nil {
		return p.run
	}
	return execDockerRunner
}

// psRunner returns the configured dockerOutputRunner, defaulting to the
// real docker CLI when none was injected.
func (p *ComposeProvider) psRunner() dockerOutputRunner {
	if p.psRun != nil {
		return p.psRun
	}
	return execDockerOutputRunner
}

// waitTimeout returns WaitTimeout, or defaultWaitTimeout if unset -- Setup
// always bounds `up --wait`, it never waits unboundedly.
func (p *ComposeProvider) waitTimeout() time.Duration {
	if p.WaitTimeout > 0 {
		return p.WaitTimeout
	}
	return defaultWaitTimeout
}

// downTimeout returns DownTimeout, or defaultDownTimeout if unset.
func (p *ComposeProvider) downTimeout() time.Duration {
	if p.DownTimeout > 0 {
		return p.DownTimeout
	}
	return defaultDownTimeout
}

// downTimeoutSeconds formats downTimeout() as the whole-second string
// `docker compose down --timeout` expects.
func (p *ComposeProvider) downTimeoutSeconds() string {
	return strconv.Itoa(int(p.downTimeout().Seconds()))
}

// composeArgs returns the leading `compose -f <file> [-p <project>]`
// prefix shared by every compose invocation (up/down), followed by sub and
// any extra arguments.
func (p *ComposeProvider) composeArgs(sub string, extra ...string) []string {
	args := []string{"compose", "-f", p.ComposeFile}
	if p.Project != "" {
		args = append(args, "-p", p.Project)
	}
	args = append(args, sub)
	args = append(args, extra...)
	return args
}

// Setup brings the compose project up: it probes the Docker daemon, then
// runs `up -d --wait [services...]`. If the daemon is unreachable, `up` is
// never attempted (spec: "Daemon down"). If `up` fails, is cancelled
// mid-flight, or the run context is found cancelled immediately after `up`
// returns, Setup self-cleans by running its own `docker compose down` on a
// bounded, DETACHED context before returning -- because the pipeline never
// calls Teardown for a provider whose Setup did not succeed (see
// provider.go's Provider.Teardown doc and design: "THE CRUX -- self-
// cleaning Setup (no-orphan guarantee)").
func (p *ComposeProvider) Setup(ctx context.Context) (err error) {
	run := p.runner()
	psRun := p.psRunner()

	probeCtx, cancel := context.WithTimeout(ctx, daemonProbeTimeout)
	probeErr := run(probeCtx, "info")
	cancel()
	if probeErr != nil {
		// Nothing was ever started -- no cleanup needed.
		return fmt.Errorf("orchestration: Docker daemon not running or not installed: %w", probeErr)
	}

	cleaned := false
	defer func() {
		if cleaned {
			return
		}
		// self-clean failures must never be silently swallowed (a leaked
		// container must be distinguishable from a clean failure) -- fold
		// detachedDown's own error, if any, into the error Setup returns.
		if cleanErr := p.detachedDown(run, psRun); cleanErr != nil {
			if err != nil {
				err = fmt.Errorf("%w (self-clean also failed, containers may be leaked: %v)", err, cleanErr)
			} else {
				err = fmt.Errorf("self-clean failed, containers may be leaked: %w", cleanErr)
			}
		}
	}()

	upArgs := []string{"compose", "-f", p.ComposeFile}
	if p.Project != "" {
		upArgs = append(upArgs, "-p", p.Project)
	}
	upArgs = append(upArgs, "up", "-d", "--wait", "--wait-timeout", strconv.Itoa(int(p.waitTimeout().Seconds())))
	upArgs = append(upArgs, p.Services...)

	if upErr := run(ctx, upArgs...); upErr != nil {
		err = fmt.Errorf("orchestration: docker compose up failed: %w", upErr)
		return err
	}

	// The cancel-arrives-between-up-completing-and-Setup-returning window:
	// `up` may return nil because it raced a cancel that arrived just after
	// its own internal work finished. Rechecking ctx.Err() here makes cancel
	// semantics uniform -- a cancelled run never reports a spuriously-
	// successful Setup, and the deferred self-clean still fires.
	if ctxErr := ctx.Err(); ctxErr != nil {
		err = ctxErr
		return err
	}

	// Setup fully succeeded: the pipeline now owns this provider's
	// Teardown, so skip the deferred self-clean.
	cleaned = true
	return nil
}

// selfCleanPollInterval is how often detachedDown polls `docker compose ps`
// while waiting for a self-cleaned project's containers to reach zero. A
// package variable (not a const) so tests can shrink it.
var selfCleanPollInterval = 200 * time.Millisecond

// selfCleanPollMargin extends detachedDown's total poll budget beyond a
// single down call's downTimeout(), giving the loop headroom to issue a
// re-down on a straggler and still observe it clear before giving up. A
// package variable (not a const) so tests can shrink it.
var selfCleanPollMargin = 10 * time.Second

// detachedDown runs `docker compose down` on a fresh, DETACHED context
// (context.Background(), bounded by downTimeout()) so that the very
// cancellation which triggered self-clean cannot also abort the cleanup
// itself (mirrors pipeline.go's teardownAndFinish detached-context
// pattern). After each `down` it polls `docker compose ps -a -q` until the
// project reports zero containers, re-issuing `down` whenever stragglers
// remain -- closing the race where a daemon-side container create/start
// (already in flight when `up`'s client process was killed) lands after
// the first `down` already ran. Polling is bounded by
// downTimeout()+selfCleanPollMargin, not a fixed attempt count, so it
// closes the race for any straggler landing before the deadline rather
// than only within a fixed short window. It returns a non-nil error
// describing why cleanup could not be confirmed complete, so a possible
// orphaned-container leak is always observable to Setup's caller instead
// of silently discarded.
func (p *ComposeProvider) detachedDown(run dockerRunner, psRun dockerOutputRunner) error {
	deadline := time.Now().Add(p.downTimeout() + selfCleanPollMargin)

	downOnce := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), p.downTimeout())
		defer cancel()
		return run(ctx, p.composeArgs("down", "--timeout", p.downTimeoutSeconds())...)
	}

	remainingCount := func() (int, error) {
		ctx, cancel := context.WithTimeout(context.Background(), psProbeTimeout)
		defer cancel()
		out, err := psRun(ctx, p.composeArgs("ps", "-a", "-q")...)
		if err != nil {
			return -1, err
		}
		out = strings.TrimSpace(out)
		if out == "" {
			return 0, nil
		}
		return len(strings.Split(out, "\n")), nil
	}

	var lastDownErr, lastPsErr error
	var lastCount int
	for {
		lastDownErr = downOnce()

		lastCount, lastPsErr = remainingCount()
		if lastPsErr == nil && lastCount == 0 {
			return nil
		}

		if time.Now().After(deadline) {
			switch {
			case lastDownErr != nil:
				return fmt.Errorf("self-clean down failed: %w", lastDownErr)
			case lastPsErr != nil:
				return fmt.Errorf("self-clean could not confirm containers removed (ps failed): %w", lastPsErr)
			default:
				return fmt.Errorf("self-clean deadline exceeded with %d container(s) still present", lastCount)
			}
		}

		time.Sleep(selfCleanPollInterval)
	}
}

// Teardown runs `docker compose down --timeout <n>`. It is only ever
// called by the pipeline for a provider whose Setup already succeeded (see
// provider.go), so no self-clean bookkeeping is needed here -- this is the
// single normal-completion teardown (spec: "Normal completion tears
// down"). `docker compose down` is idempotent, so this is also safe to run
// even if Setup's own self-clean already fired for some other reason.
func (p *ComposeProvider) Teardown(ctx context.Context) error {
	run := p.runner()
	if err := run(ctx, p.composeArgs("down", "--timeout", p.downTimeoutSeconds())...); err != nil {
		return fmt.Errorf("orchestration: docker compose down failed: %w", err)
	}
	return nil
}
