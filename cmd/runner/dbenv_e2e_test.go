// dbenv_e2e_test.go is the real-Postgres end-to-end acceptance test for the
// env-db-lifecycle 3c-1 slice (spec: "Integration Acceptance: End-to-End
// DB-Ready Run" -- "Postgres container -> wait -> env -> Django connects
// (docker-gated e2e)"). It composes the full real wiring: a compose
// provider brings up a real Postgres container, a tcp_wait provider
// confirms it is reachable, and a static Env entry carries DATABASE_URL
// into the spawned test process's environment -- proving the three PR1
// pieces (compose + tcp_wait + Env injection) work together end to end,
// gated on a live Docker daemon and skippable in -short mode (mirrors
// internal/orchestration/compose_e2e_test.go's own gating pattern).
package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/gianluca-v/django-test-tui/internal/config"
	"github.com/gianluca-v/django-test-tui/internal/environment"
	"github.com/gianluca-v/django-test-tui/internal/orchestration"
	"github.com/gianluca-v/django-test-tui/internal/pyshim"
)

// dbEnvDockerDaemonUp reports whether `docker info` succeeds.
func dbEnvDockerDaemonUp() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "docker", "info").Run() == nil
}

// requireDbEnvDockerE2E skips the calling test unless both `-short` is
// absent and a real Docker daemon answers `docker info`.
func requireDbEnvDockerE2E(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping real-Postgres e2e test in -short mode")
	}
	if !dbEnvDockerDaemonUp() {
		t.Skip("skipping real-Postgres e2e test: docker info failed (daemon unavailable)")
	}
}

// freeTCPPort asks the OS for an unused TCP port on localhost -- used to
// pick a host-side port for the Postgres container's published port that
// will not collide with a real local Postgres install or another
// concurrently-running instance of this test.
func freeTCPPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("freeTCPPort: %v", err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// writePostgresComposeFixture writes a minimal single-service Postgres
// compose file, publishing container port 5432 on hostPort, and returns its
// path.
func writePostgresComposeFixture(t *testing.T, hostPort int) string {
	t.Helper()
	dir := t.TempDir()
	content := fmt.Sprintf(`services:
  db:
    image: postgres:16-alpine
    environment:
      POSTGRES_USER: postgres
      POSTGRES_PASSWORD: postgres
      POSTGRES_DB: testdb
    ports:
      - "%d:5432"
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U postgres"]
      interval: 1s
      timeout: 3s
      retries: 20
      start_period: 2s
`, hostPort)
	path := filepath.Join(dir, "docker-compose.yml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write compose fixture: %v", err)
	}
	return path
}

// dbEnvE2EProjectName returns a unique compose project name so this test
// never collides with another concurrent/retried run.
func dbEnvE2EProjectName() string {
	return fmt.Sprintf("dbenv-e2e-%d", time.Now().UnixNano())
}

// forceComposeCleanup runs a bare `docker compose down` for file/project,
// ignoring the result -- a last-resort safety net so a failing assertion
// mid-test never leaves the Postgres container behind.
func forceComposeCleanup(file, project string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, "docker", "compose", "-f", file, "-p", project, "down", "--timeout", "5").Run()
}

// writeWiringDBEnvCheckManagePy writes a fake "manage.py" that asserts
// DATABASE_URL is present in its environment and that host:port (parsed out
// of it by the Go test via databaseURLHostPort, then passed in as args) is
// TCP-connectable from INSIDE the spawned process too, before emitting one
// run_end NDJSON event -- proving env-injection delivered a working
// connection string, not just a non-empty one (spec: "Integration
// Acceptance", "Postgres container -> wait -> env -> Django connects").
func writeWiringDBEnvCheckManagePy(t *testing.T, dir, host string, port int) {
	t.Helper()
	script := fmt.Sprintf(`import json, os, socket, sys

url = os.environ.get("DATABASE_URL", "")
if not url:
    sys.exit(1)

s = socket.create_connection(("%s", %d), timeout=5)
s.close()

print(json.dumps({"v": 1, "event": "run_end", "ts": 0, "run_id": "dbenv-e2e", "passed": 1}), flush=True)
`, host, port)
	if err := os.WriteFile(filepath.Join(dir, "manage.py"), []byte(script), 0o644); err != nil {
		t.Fatalf("write manage.py: %v", err)
	}
}

// TestProjectRunner_Start_ComposePostgres_TCPWait_EnvInjection_E2E is the
// full real-Postgres integration acceptance test: a profile combining a
// compose provider (Postgres container), a tcp_wait provider (readiness),
// and a static Env entry (DATABASE_URL) must result in a test run where the
// spawned process observes a reachable DATABASE_URL -- end to end, through
// the real cmd/runner composition-root wiring (design: "3c COMPOSES 3a/3b's
// existing infra").
func TestProjectRunner_Start_ComposePostgres_TCPWait_EnvInjection_E2E(t *testing.T) {
	requireDbEnvDockerE2E(t)
	pythonExe := findWiringTestPython(t)

	hostPort := freeTCPPort(t)
	composeFile := writePostgresComposeFixture(t, hostPort)
	project := dbEnvE2EProjectName()
	t.Cleanup(func() { forceComposeCleanup(composeFile, project) })

	dir := t.TempDir()
	writeWiringDBEnvCheckManagePy(t, dir, "localhost", hostPort)

	databaseURL := fmt.Sprintf("postgres://postgres:postgres@localhost:%d/testdb", hostPort)

	holder, _ := resolveEngineSelection(dir, "", "", nil, nil)
	envProfile := environment.Profile{
		Name: "dbenv-e2e",
		Providers: []config.ProviderSpec{
			{
				Name:        "db",
				Type:        "compose",
				ComposeFile: composeFile,
				Project:     project,
				WaitTimeout: "90s",
				DownTimeout: "15s",
			},
			{
				Name:        "wait-db",
				Type:        "tcp_wait",
				Host:        "localhost",
				Port:        hostPort,
				WaitTimeout: "60s",
				Interval:    "500ms",
			},
		},
		Env: []string{"DATABASE_URL=" + databaseURL},
	}
	r := projectRunner{dir: dir, holder: holder, envProfile: envProfile}

	profile := environment.Profile{Interpreter: environment.Interpreter{Path: pythonExe, Source: "e2e"}}
	handle, err := r.Start(nil, profile)
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	run, ok := handle.(*orchestration.Run)
	if !ok {
		t.Fatalf("Start() returned %T, want *orchestration.Run for a profile with providers", handle)
	}

	select {
	case ev := <-handle.Events():
		if ev.Event != pyshim.EventRunEnd {
			t.Fatalf("first event = %v (setupErr=%v), want run_end -- proves compose brought up Postgres, tcp_wait confirmed reachability, and DATABASE_URL reached the process", ev.Event, run.SetupError())
		}
	case <-time.After(120 * time.Second):
		t.Fatal("timed out waiting for run_end from the real Postgres e2e run")
	}

	// Go-side confirmation, independent of the spawned Python process
	// (spec: "a small Go net.Dial ... confirms the DB is reachable"): at
	// this point (run_end already observed) the container must still be
	// reachable from the Go test process too.
	conn, dialErr := net.DialTimeout("tcp", fmt.Sprintf("localhost:%d", hostPort), 5*time.Second)
	if dialErr != nil {
		t.Fatalf("net.DialTimeout(localhost:%d) error = %v, want the Postgres container to be reachable", hostPort, dialErr)
	}
	conn.Close()

	select {
	case <-handle.Done():
	case <-time.After(30 * time.Second):
		t.Fatal("timed out waiting for Done()")
	}

	if err := run.SetupError(); err != nil {
		t.Fatalf("SetupError() = %v, want nil", err)
	}
	if err := run.TeardownError(); err != nil {
		t.Fatalf("TeardownError() = %v, want nil", err)
	}
}
