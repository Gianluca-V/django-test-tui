package runner

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
