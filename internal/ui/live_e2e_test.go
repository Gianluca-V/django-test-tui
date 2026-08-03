package ui

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/exp/teatest"

	"github.com/gianluca-v/django-test-tui/internal/discovery"
	"github.com/gianluca-v/django-test-tui/internal/environment"
	"github.com/gianluca-v/django-test-tui/internal/pyshim"
	"github.com/gianluca-v/django-test-tui/internal/runner"
	"github.com/gianluca-v/django-test-tui/internal/ui/runscreen"
)

// realProjectDiscoverer and realProjectRunner mirror cmd/runner/main.go's
// production wiring (project detection -> interpreter resolution -> AST
// scan / shim extraction + Spawn), duplicated here rather than imported
// because they are unexported in package main. This is the ONLY place in
// internal/ui that imports internal/runner/internal/discovery/
// internal/environment's concrete types directly -- and only from a
// _test.go file -- internal/ui's production code depends solely on the
// Discoverer/TestRunner/environment.Resolver interfaces (see design: "UI
// depends on interfaces, not concretes").
type realProjectDiscoverer struct {
	dir string
}

func (d realProjectDiscoverer) Discover() (discovery.Tree, error) {
	root, err := discovery.FindProjectRoot(d.dir)
	if err != nil {
		return discovery.Tree{}, err
	}
	interps, err := (environment.DefaultResolver{ProjectDir: root}).Detect()
	if err != nil {
		return discovery.Tree{}, err
	}
	interp := interps[0]
	return discovery.Scan(discovery.Interpreter{Path: interp.Path, Args: interp.Args}, root, nil, nil)
}

type realProjectRunner struct {
	pythonExe string
	dir       string
}

func (r realProjectRunner) StartFallback(selection []string, profile environment.Profile) (FallbackHandle, error) {
	cfg := runner.Config{Selection: selection, BaseEnv: os.Environ()}
	return runner.SpawnFallback(context.Background(), r.pythonExe, r.dir, cfg), nil
}

func (r realProjectRunner) Start(selection []string, profile environment.Profile) (RunHandle, error) {
	extracted, err := pyshim.Extract()
	if err != nil {
		return nil, err
	}

	cfg := runner.Config{Extracted: extracted, Selection: selection, BaseEnv: os.Environ()}
	run, err := runner.Spawn(context.Background(), r.pythonExe, r.dir, cfg)
	if err != nil {
		extracted.Cleanup()
		return nil, err
	}

	go func() {
		<-run.Done()
		extracted.Cleanup()
	}()

	return run, nil
}

// TestLiveResultsE2E_RealDjangoRunThroughFullUIEventPath drives a REAL
// spawned Django test run (scratch venv, real Django install, minimal
// fixture project) through the full internal/ui event path -- Init ->
// discovery -> tree selection -> "run selected" -> real NDJSON events
// bridged by waitForEvents into live per-test status -> the completed
// terminal state -- via a real tea.Program (teatest), reusing the 1b
// scratch-venv pattern (internal/runner/django_e2e_test.go) rather than
// any fake.
func TestLiveResultsE2E_RealDjangoRunThroughFullUIEventPath(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real Django end-to-end UI flow in -short mode")
	}

	pythonExe := findE2EPython(t)

	venvDir := t.TempDir()
	venvPython := createVenvWithDjangoForUIE2E(t, pythonExe, venvDir)

	projectDir := t.TempDir()
	writeFixtureDjangoProjectForUIE2E(t, projectDir)

	tm := teatest.NewTestModel(
		t,
		NewModel(realProjectDiscoverer{dir: projectDir}, realProjectRunner{pythonExe: venvPython, dir: projectDir}),
		teatest.WithInitialTermSize(100, 30),
	)

	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("testapp/tests.py"))
	}, teatest.WithDuration(30*time.Second))

	// No tree selection is made -- "run selected" with an empty selection
	// runs the whole discovered suite (one passing, one failing test).
	tm.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})

	// A single WaitFor spanning start-to-completion (rather than several
	// narrower WaitFor calls for "running", "[PASS]", etc.) is
	// deliberate: teatest.WaitFor drains tm.Output() as it polls, so an
	// earlier WaitFor can race past and consume the very bytes a later,
	// narrower WaitFor is waiting to see again (a real Django run against
	// a two-test suite can complete between two 50ms polls) -- there is
	// no guarantee of a redraw after the state that satisfied an
	// intermediate condition. Waiting once for the true terminal
	// condition -- specific enough (exact pass/fail counts) to double as
	// the run_end counter assertion -- sidesteps that race entirely.
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("completed: 1 passed, 1 failed"))
	}, teatest.WithDuration(90*time.Second))

	// 1f extension: verbose detail shows the failing test's traceback, and
	// rerun-failed re-runs only it. Row 0 is expected to be test_fail --
	// Django's default TestLoader sorts test methods alphabetically
	// ("test_fail" < "test_pass"), and for a full-suite (empty selection)
	// run, runscreen.Model.upsert's "unknown id" path appends rows in
	// test_start arrival order, which follows that same sorted order.
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter})
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("AssertionError"))
	}, teatest.WithDuration(10*time.Second))

	tm.Send(tea.KeyMsg{Type: tea.KeyEsc})
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("completed: 1 passed, 1 failed"))
	}, teatest.WithDuration(10*time.Second))

	tm.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'f'}})
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("completed: 0 passed, 1 failed"))
	}, teatest.WithDuration(90*time.Second))

	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(5*time.Second))

	final := tm.FinalModel(t).(Model)
	if final.runScreen.State() != runscreen.StateCompleted {
		t.Fatalf("runScreen.State() = %v, want StateCompleted", final.runScreen.State())
	}

	// After rerun-failed, runScreen is a brand-new Model (fresh generation)
	// seeded from exactly the failed-set selection -- exactly one row,
	// still failing (test_fail is deterministically failing, no test-order
	// dependent side effect makes it pass on rerun).
	rows := final.runScreen.Rows()
	if len(rows) != 1 || rows[0].Status != runscreen.StatusFail {
		t.Errorf("after rerun-failed, runScreen.Rows() = %+v, want exactly one StatusFail row (only test_fail re-ran)", rows)
	}
	counts := final.runScreen.Counts()
	if counts.Passed != 0 || counts.Failed != 1 {
		t.Errorf("after rerun-failed, runScreen.Counts() = %+v, want Passed=0 Failed=1", counts)
	}

	// The verbose pane opened earlier is untouched by navigating back
	// (Esc only switches the active screen, not verboseScreen itself) --
	// its captured traceback must still be there.
	if verboseView := final.verboseScreen.View(); !bytes.Contains([]byte(verboseView), []byte("AssertionError")) {
		t.Errorf("final.verboseScreen.View() = %q, want it to still contain the captured traceback", verboseView)
	}
}

func findE2EPython(t *testing.T) string {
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
	t.Skip("no python interpreter found on PATH; skipping real Django end-to-end UI flow")
	return ""
}

func createVenvWithDjangoForUIE2E(t *testing.T, pythonExe, venvDir string) string {
	t.Helper()

	if out, err := exec.Command(pythonExe, "-m", "venv", venvDir).CombinedOutput(); err != nil {
		t.Skipf("could not create a scratch venv (%v): %s", err, out)
	}

	venvPython := venvPythonPathForUIE2E(venvDir)
	installCmd := exec.Command(venvPython, "-m", "pip", "install", "--quiet", "django")
	if out, err := installCmd.CombinedOutput(); err != nil {
		t.Skipf("could not pip install django into the scratch venv (network/pip unavailable?): %v: %s", err, out)
	}
	return venvPython
}

func venvPythonPathForUIE2E(venvDir string) string {
	if runtime.GOOS == "windows" {
		return filepath.Join(venvDir, "Scripts", "python.exe")
	}
	return filepath.Join(venvDir, "bin", "python")
}

const uiE2EManagePy = `import os
import sys


def main():
    os.environ.setdefault("DJANGO_SETTINGS_MODULE", "djangoproj.settings")
    from django.core.management import execute_from_command_line

    execute_from_command_line(sys.argv)


if __name__ == "__main__":
    main()
`

const uiE2ESettingsPy = `SECRET_KEY = "ui-e2e-fixture-not-a-real-secret"
DEBUG = True
INSTALLED_APPS = [
    "django.contrib.contenttypes",
    "django.contrib.auth",
    "testapp",
]
DATABASES = {
    "default": {
        "ENGINE": "django.db.backends.sqlite3",
        "NAME": ":memory:",
    }
}
USE_TZ = True
`

const uiE2ETestsPy = `from django.test import SimpleTestCase


class SmokeTests(SimpleTestCase):
    def test_pass(self):
        self.assertEqual(1 + 1, 2)

    def test_fail(self):
        self.assertEqual(1 + 1, 3)
`

// writeFixtureDjangoProjectForUIE2E generates a minimal, throwaway Django
// project (never committed -- written fresh into dir, normally
// t.TempDir()) with one passing and one failing test, enough to drive a
// real run through discovery, selection, live status updates for both
// outcomes, and a completed terminal state.
func writeFixtureDjangoProjectForUIE2E(t *testing.T, dir string) {
	t.Helper()
	files := map[string]string{
		"manage.py":              uiE2EManagePy,
		"djangoproj/__init__.py": "",
		"djangoproj/settings.py": uiE2ESettingsPy,
		"testapp/__init__.py":    "",
		"testapp/tests.py":       uiE2ETestsPy,
	}
	for rel, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", filepath.Dir(full), err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", full, err)
		}
	}
}
