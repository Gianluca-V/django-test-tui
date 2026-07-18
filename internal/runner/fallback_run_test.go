package runner

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/gianluca-v/django-test-tui/internal/runner/textparse"
)

// TestSpawnFallback_CapturesCombinedOutputAndParsesResult is a real
// subprocess test (see go-testing skill: "Real external command; skip in
// -short") proving SpawnFallback's plumbing end to end -- spawn, capture
// stdout+stderr (Django's default TextTestRunner writes its report to
// stderr), and parse via internal/runner/textparse.Parse -- without needing
// a real Django install: a fake manage.py stands in, printing canned
// unittest-style text output. Real Django's exact text format is validated
// separately in internal/runner/textparse's own real-Django test.
func TestSpawnFallback_CapturesCombinedOutputAndParsesResult(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real subprocess SpawnFallback test in -short mode")
	}

	pythonExe := findFallbackRunPython(t)
	dir := t.TempDir()
	writeFakeManagePy(t, dir, fakeManagePyMixedOutput)

	cfg := Config{}
	r := SpawnFallback(context.Background(), pythonExe, dir, cfg)

	select {
	case <-r.Done():
	case <-time.After(15 * time.Second):
		t.Fatalf("timed out waiting for SpawnFallback to finish")
	}

	summary, err := r.Result()
	if err != nil {
		t.Fatalf("Result() error = %v, want nil", err)
	}
	if summary.Total != 2 {
		t.Errorf("Total = %d, want 2", summary.Total)
	}
	if summary.Failed != 1 {
		t.Errorf("Failed = %d, want 1", summary.Failed)
	}
	if len(summary.Failures) != 1 || summary.Failures[0].ID != "test_fail (app.tests.FooTest)" {
		t.Errorf("Failures = %+v, want exactly one entry for test_fail", summary.Failures)
	}
}

// TestSpawnFallback_NoSummaryLine_SurfacesParseError covers the case where
// the process produces no recognizable report at all (e.g. it crashed
// before Django's TextTestRunner ever ran) -- Result() must surface
// textparse.ErrSummaryNotFound rather than silently returning a zero-value
// Summary that looks like "ran zero tests successfully".
func TestSpawnFallback_NoSummaryLine_SurfacesParseError(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real subprocess SpawnFallback test in -short mode")
	}

	pythonExe := findFallbackRunPython(t)
	dir := t.TempDir()
	writeFakeManagePy(t, dir, fakeManagePyNoSummary)

	cfg := Config{}
	r := SpawnFallback(context.Background(), pythonExe, dir, cfg)

	select {
	case <-r.Done():
	case <-time.After(15 * time.Second):
		t.Fatalf("timed out waiting for SpawnFallback to finish")
	}

	_, err := r.Result()
	if !errors.Is(err, textparse.ErrSummaryNotFound) {
		t.Fatalf("Result() error = %v, want textparse.ErrSummaryNotFound", err)
	}
}

// TestSpawnFallback_Cancel_TerminatesProcessPromptly closes the orphaned-
// process gap flagged by sdd-verify (obs #76 WARNING): production wiring
// previously passed context.Background() into SpawnFallback with no way to
// ever cancel it, and FallbackRun exposed no Cancel() method at all -- a
// user quitting the TUI mid-fallback-re-run left the spawned process
// (here, one that sleeps far longer than any reasonable test timeout)
// running forever. Cancel() must kill the direct process promptly instead
// of the test having to wait out the full sleep, and must remain safe to
// call again once Done() has already closed.
func TestSpawnFallback_Cancel_TerminatesProcessPromptly(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real subprocess SpawnFallback test in -short mode")
	}

	pythonExe := findFallbackRunPython(t)
	dir := t.TempDir()
	writeFakeManagePy(t, dir, fakeManagePySleepsIndefinitely)

	cfg := Config{}
	r := SpawnFallback(context.Background(), pythonExe, dir, cfg)

	// Give the child process a moment to actually start before cancelling,
	// so this genuinely proves an in-flight kill rather than racing the
	// process's own startup.
	time.Sleep(200 * time.Millisecond)

	if err := r.Cancel(); err != nil {
		t.Fatalf("Cancel() error = %v, want nil", err)
	}

	select {
	case <-r.Done():
	case <-time.After(5 * time.Second):
		t.Fatalf("Done() did not close within 5s of Cancel() -- process was not killed promptly (fake script sleeps 30s, so a hang here means Cancel() is a no-op)")
	}

	// The killed process produced no recognizable Django text report, so
	// Result() must surface a parse error rather than a misleading
	// zero-value "ran zero tests successfully" Summary.
	if _, err := r.Result(); err == nil {
		t.Fatalf("Result() error = nil after Cancel(), want a parse error (killed process produced no summary)")
	}

	// Cancel() must remain safe (idempotent, no panic) once Done() has
	// already closed.
	if err := r.Cancel(); err != nil {
		t.Fatalf("Cancel() after Done() error = %v, want nil (idempotent)", err)
	}
}

// TestSpawnFallback_Cancel_ConcurrentCallsAreSafe proves Cancel() tolerates
// concurrent callers without a panic or double-close race (run with
// -race, per the calling prompt's gate) -- e.g. the UI dispatching Cancel()
// from a quit keypress while the run is independently reaching its own
// terminal state at nearly the same instant.
func TestSpawnFallback_Cancel_ConcurrentCallsAreSafe(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real subprocess SpawnFallback test in -short mode")
	}

	pythonExe := findFallbackRunPython(t)
	dir := t.TempDir()
	writeFakeManagePy(t, dir, fakeManagePySleepsIndefinitely)

	cfg := Config{}
	r := SpawnFallback(context.Background(), pythonExe, dir, cfg)

	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = r.Cancel()
		}()
	}
	wg.Wait()

	select {
	case <-r.Done():
	case <-time.After(5 * time.Second):
		t.Fatalf("Done() did not close within 5s of concurrent Cancel() calls")
	}
}

func findFallbackRunPython(t *testing.T) string {
	t.Helper()
	candidates := []string{"python3", "python"}
	if runtime.GOOS == "windows" {
		candidates = []string{"python", "python3"}
	}
	for _, candidate := range candidates {
		if p, err := exec.LookPath(candidate); err == nil {
			return p
		}
	}
	t.Skip("no python interpreter found on PATH; skipping real subprocess SpawnFallback test")
	return ""
}

func writeFakeManagePy(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "manage.py"), []byte(content), 0o644); err != nil {
		t.Fatalf("write fake manage.py: %v", err)
	}
}

const fakeManagePyMixedOutput = `import sys
sys.stderr.write(".F\n")
sys.stderr.write("======================================================================\n")
sys.stderr.write("FAIL: test_fail (app.tests.FooTest)\n")
sys.stderr.write("----------------------------------------------------------------------\n")
sys.stderr.write("Traceback (most recent call last):\n")
sys.stderr.write("AssertionError: boom\n")
sys.stderr.write("\n")
sys.stderr.write("----------------------------------------------------------------------\n")
sys.stderr.write("Ran 2 tests in 0.001s\n")
sys.stderr.write("\n")
sys.stderr.write("FAILED (failures=1)\n")
sys.exit(1)
`

const fakeManagePyNoSummary = `import sys
sys.stderr.write("Traceback (most recent call last):\n")
sys.stderr.write("ModuleNotFoundError: No module named 'django'\n")
sys.exit(1)
`

const fakeManagePySleepsIndefinitely = `import sys
import time
time.sleep(30)
sys.stderr.write("Ran 0 tests in 30.000s\n\nOK\n")
`
