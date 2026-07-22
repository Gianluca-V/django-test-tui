package orchestration

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// composeFixture is a minimal, fast-starting service with a trivial
// healthcheck so `up --wait` has something real to wait on (spec: "Real-
// Docker e2e is daemon-gated" / design: "tiny single-service compose
// fixture w/ healthcheck").
const composeFixture = `services:
  app:
    image: alpine:3.19
    command: ["sleep", "300"]
    healthcheck:
      test: ["CMD", "true"]
      interval: 1s
      timeout: 1s
      retries: 3
      start_period: 1s
`

// dockerDaemonUp reports whether `docker info` succeeds, gating the e2e
// tests so they skip cleanly (not fail) when the daemon is unavailable
// (spec: "Real-Docker e2e is daemon-gated", "Daemon unavailable in CI").
func dockerDaemonUp() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "docker", "info").Run() == nil
}

// requireDockerE2E skips the calling test unless both `-short` is absent
// and a real Docker daemon answers `docker info`.
func requireDockerE2E(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping real-Docker e2e test in -short mode")
	}
	if !dockerDaemonUp() {
		t.Skip("skipping real-Docker e2e test: docker info failed (daemon unavailable)")
	}
}

// writeComposeFixture writes composeFixture to a fresh temp directory and
// returns its path.
func writeComposeFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "docker-compose.yml")
	if err := os.WriteFile(path, []byte(composeFixture), 0o644); err != nil {
		t.Fatalf("write compose fixture: %v", err)
	}
	return path
}

// e2eProjectName returns a unique compose project name so parallel/retried
// test runs never collide over the same containers.
func e2eProjectName(t *testing.T) string {
	t.Helper()
	return fmt.Sprintf("envtest-%d", time.Now().UnixNano())
}

// containerIDs runs `docker compose -f file -p project ps -q` and returns
// the (possibly empty) list of container IDs still known to the project.
func containerIDs(t *testing.T, file, project string) []string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, "docker", "compose", "-f", file, "-p", project, "ps", "-a", "-q")
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("docker compose ps -a -q: %v", err)
	}
	var ids []string
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if line != "" {
			ids = append(ids, line)
		}
	}
	return ids
}

// forceCleanup runs a bare `docker compose down` for file/project,
// ignoring the result -- a last-resort safety net so a failing assertion
// mid-test never leaves containers behind.
func forceCleanup(file, project string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, "docker", "compose", "-f", file, "-p", project, "down", "--timeout", "5").Run()
}

func TestComposeProvider_E2E_UpAndTeardown(t *testing.T) {
	requireDockerE2E(t)

	file := writeComposeFixture(t)
	project := e2eProjectName(t)
	t.Cleanup(func() { forceCleanup(file, project) })

	p := &ComposeProvider{
		NameStr:     "e2e-app",
		ComposeFile: file,
		Project:     project,
		WaitTimeout: 30 * time.Second,
		DownTimeout: 10 * time.Second,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	if err := p.Setup(ctx); err != nil {
		t.Fatalf("Setup() unexpected error: %v", err)
	}

	if ids := containerIDs(t, file, project); len(ids) == 0 {
		t.Fatal("expected at least one running container after Setup, found none")
	}

	if err := p.Teardown(ctx); err != nil {
		t.Fatalf("Teardown() unexpected error: %v", err)
	}

	if ids := containerIDs(t, file, project); len(ids) != 0 {
		t.Fatalf("expected zero containers after Teardown, found %v", ids)
	}
}

// TestComposeProvider_E2E_CancelMidUp_LeavesNoContainers proves the
// headline no-orphaned-containers guarantee end-to-end: a real cancel
// arriving while a real `docker compose up` is in flight must not leave
// any container behind (spec: "Cancel during up").
func TestComposeProvider_E2E_CancelMidUp_LeavesNoContainers(t *testing.T) {
	requireDockerE2E(t)

	file := writeComposeFixture(t)
	project := e2eProjectName(t)
	t.Cleanup(func() { forceCleanup(file, project) })

	p := &ComposeProvider{
		NameStr:     "e2e-app",
		ComposeFile: file,
		Project:     project,
		WaitTimeout: 30 * time.Second,
		DownTimeout: 10 * time.Second,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)
	go func() { errCh <- p.Setup(ctx) }()

	// Give `up` a moment to actually start pulling/creating containers
	// before cancelling, so this test exercises real partial-startup
	// cleanup rather than a cancel that beats compose to the punch.
	time.Sleep(750 * time.Millisecond)
	cancel()

	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("expected Setup() to return an error when cancelled mid-up")
		}
	case <-time.After(60 * time.Second):
		t.Fatal("Setup() did not return within 60s of cancel")
	}

	if ids := containerIDs(t, file, project); len(ids) != 0 {
		t.Fatalf("no-orphaned-containers guarantee violated: found containers after cancel-mid-up: %v", ids)
	}
}
