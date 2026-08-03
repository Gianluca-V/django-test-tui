package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/gianluca-v/django-test-tui/internal/pyshim"
	"github.com/gianluca-v/django-test-tui/internal/runner"
	"github.com/gianluca-v/django-test-tui/internal/ui"
)

// TestCoverageE2E_RealCoverageRunAndReport exercises the whole coverage
// integration end to end against a real interpreter: runner.Config's
// `coverage run` argv wrap (real spawn), then coverageParams.compute()'s
// post-run `coverage json` + ParseCoverageJSON. It uses a fixture that runs
// measurable Python (a module with one exercised and one un-exercised
// function), so the parsed report must show a real, partial percentage -- no
// Django needed, since coverage measures whatever Python actually runs.
func TestCoverageE2E_RealCoverageRunAndReport(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real coverage end-to-end test in -short mode")
	}

	pythonExe := findWiringTestPython(t)

	venvDir := t.TempDir()
	if out, err := exec.Command(pythonExe, "-m", "venv", venvDir).CombinedOutput(); err != nil {
		t.Skipf("could not create a scratch venv (%v): %s", err, out)
	}
	venvPython := venvPythonForTest(venvDir)
	if out, err := exec.Command(venvPython, "-m", "pip", "install", "--quiet", "coverage").CombinedOutput(); err != nil {
		t.Skipf("could not pip install coverage into the scratch venv: %v: %s", err, out)
	}

	proj := t.TempDir()
	// manage.py runs measurable code (calls covered(), never touches
	// uncovered()) and emits run_end so the run does not fall back. It ignores
	// the shim's `test --testrunner=...` argv entirely -- we are measuring
	// coverage plumbing, not Django.
	writeFile(t, filepath.Join(proj, "logic.py"), `def covered(x):
    return x + 1


def uncovered(x):
    return x - 1
`)
	writeFile(t, filepath.Join(proj, "manage.py"), `import json
from logic import covered

covered(1)
print(json.dumps({"v": 1, "event": "run_end", "ts": 0, "run_id": "cov-e2e", "passed": 1}), flush=True)
`)

	extracted, err := pyshim.Extract()
	if err != nil {
		t.Fatalf("pyshim.Extract() error = %v", err)
	}
	defer extracted.Cleanup()

	dataFile := filepath.Join(t.TempDir(), "cov.data")
	cfg := runner.Config{
		Extracted: extracted,
		BaseEnv:   os.Environ(),
		Coverage:  &runner.CoverageConfig{DataFile: dataFile},
	}

	r, err := runner.Spawn(context.Background(), venvPython, proj, cfg)
	if err != nil {
		t.Fatalf("Spawn() error = %v", err)
	}

	select {
	case <-r.Done():
	case <-time.After(60 * time.Second):
		t.Fatalf("timed out waiting for the coverage-wrapped run to finish; stderr=%s", r.StderrSnapshot())
	}

	params := coverageParams{
		interpPath: venvPython,
		root:       proj,
		dataFile:   dataFile,
		shimDir:    extracted.Dir,
	}
	report := params.compute()
	if report.Err != nil {
		t.Fatalf("coverage compute error = %v", report.Err)
	}
	if len(report.Files) == 0 {
		t.Fatalf("no files in coverage report; want at least logic.py + manage.py")
	}

	var logic *ui.CoverageFileRow
	for i := range report.Files {
		if filepath.Base(report.Files[i].Path) == "logic.py" {
			logic = &report.Files[i]
		}
	}
	if logic == nil {
		t.Fatalf("logic.py missing from coverage report; got %+v", report.Files)
	}
	// covered() ran, uncovered() did not -> logic.py must be partially covered
	// with at least one missing line, and never the injected shim.
	if logic.Percent <= 0 || logic.Percent >= 100 {
		t.Errorf("logic.py coverage = %.1f%%, want partial (0 < p < 100)", logic.Percent)
	}
	if logic.MissingLines < 1 {
		t.Errorf("logic.py MissingLines = %d, want >= 1 (uncovered() never ran)", logic.MissingLines)
	}
	if report.TotalPercent <= 0 || report.TotalPercent > 100 {
		t.Errorf("TotalPercent = %.1f, want a real percentage in (0, 100]", report.TotalPercent)
	}
}

// venvPythonForTest returns the interpreter path inside a freshly-created venv.
func venvPythonForTest(venvDir string) string {
	if runtime.GOOS == "windows" {
		return filepath.Join(venvDir, "Scripts", "python.exe")
	}
	return filepath.Join(venvDir, "bin", "python")
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
