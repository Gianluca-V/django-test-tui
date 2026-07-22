package orchestration

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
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
func (p *ComposeProvider) Setup(ctx context.Context) error {
	run := p.runner()

	probeCtx, cancel := context.WithTimeout(ctx, daemonProbeTimeout)
	err := run(probeCtx, "info")
	cancel()
	if err != nil {
		// Nothing was ever started -- no cleanup needed.
		return fmt.Errorf("orchestration: Docker daemon not running or not installed: %w", err)
	}

	cleaned := false
	defer func() {
		if !cleaned {
			p.detachedDown(run)
		}
	}()

	upArgs := []string{"compose", "-f", p.ComposeFile}
	if p.Project != "" {
		upArgs = append(upArgs, "-p", p.Project)
	}
	upArgs = append(upArgs, "up", "-d", "--wait")
	if p.WaitTimeout > 0 {
		upArgs = append(upArgs, "--wait-timeout", strconv.Itoa(int(p.WaitTimeout.Seconds())))
	}
	upArgs = append(upArgs, p.Services...)

	if err := run(ctx, upArgs...); err != nil {
		return fmt.Errorf("orchestration: docker compose up failed: %w", err)
	}

	// The cancel-arrives-between-up-completing-and-Setup-returning window:
	// `up` may return nil because it raced a cancel that arrived just after
	// its own internal work finished. Rechecking ctx.Err() here makes cancel
	// semantics uniform -- a cancelled run never reports a spuriously-
	// successful Setup, and the deferred self-clean still fires.
	if err := ctx.Err(); err != nil {
		return err
	}

	// Setup fully succeeded: the pipeline now owns this provider's
	// Teardown, so skip the deferred self-clean.
	cleaned = true
	return nil
}

// selfCleanRetryDelay separates the two `down` attempts in detachedDown.
// When `up` is killed mid-flight (e.g. via context cancellation), the
// Docker Engine API call it already issued can still land a moment later
// -- the client process dies, but the daemon-side container create/start
// it triggered is not itself cancelled. A `down` run immediately after can
// therefore race a container that "appears" a beat later. A short second
// attempt catches that straggler without meaningfully slowing Setup's
// error path. A package variable (not a const) so tests can shrink it to
// avoid waiting out the real default.
var selfCleanRetryDelay = 2 * time.Second

// detachedDown runs `docker compose down` on a fresh, DETACHED context
// (context.Background(), bounded by downTimeout()) so that the very
// cancellation which triggered self-clean cannot also abort the cleanup
// itself (mirrors pipeline.go's teardownAndFinish detached-context
// pattern). It runs twice, selfCleanRetryDelay apart, to close the
// daemon-side straggler race documented on selfCleanRetryDelay. Both
// results are intentionally discarded: this is a best-effort safety net
// inside Setup's own error path (docker compose down is idempotent and
// cheap to repeat), not a reportable Teardown call.
func (p *ComposeProvider) detachedDown(run dockerRunner) {
	downOnce := func() {
		ctx, cancel := context.WithTimeout(context.Background(), p.downTimeout())
		defer cancel()
		_ = run(ctx, p.composeArgs("down", "--timeout", p.downTimeoutSeconds())...)
	}

	downOnce()
	time.Sleep(selfCleanRetryDelay)
	downOnce()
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
