package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/gianluca-v/django-test-tui/internal/pyshim"
)

// TestDjangoE2E_RealShimAgainstRealDjangoProject is the real end-to-end
// validation carried forward from PR1a as a risk (see apply-progress:
// "runnershim.runner.NDJSONRunner is unverified against real Django"): it
// builds a scratch venv, installs real Django into it, generates a minimal
// fixture Django project, and spawns a REAL `manage.py test
// --testrunner=<extracted>.NDJSONRunner` run through this package's real
// Spawn() (build-tagged per OS), asserting genuine NDJSON events
// (run_start, test_end, run_end) arrive over the real OS pipe.
//
// This is the first time runnershim.runner.NDJSONRunner -- written in
// PR1a from design/knowledge of the Django 4.x+ DiscoverRunner API surface
// but never previously imported -- is actually exercised against a live
// Django installation.
func TestDjangoE2E_RealShimAgainstRealDjangoProject(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real Django end-to-end smoke test in -short mode")
	}

	pythonExe := findSmokeTestPython(t)

	venvDir := t.TempDir()
	venvPython := createVenvWithDjango(t, pythonExe, venvDir)

	projectDir := t.TempDir()
	writeFixtureDjangoProject(t, projectDir)

	extracted, err := pyshim.Extract()
	if err != nil {
		t.Fatalf("pyshim.Extract() error = %v", err)
	}
	defer extracted.Cleanup()

	cfg := Config{Extracted: extracted, BaseEnv: os.Environ()}

	r, err := Spawn(context.Background(), venvPython, projectDir, cfg)
	if err != nil {
		t.Fatalf("Spawn() error = %v", err)
	}

	var sawRunStart, sawSuiteBuilt, sawTestEnd, sawRunEnd bool
	deadline := time.After(90 * time.Second)
drain:
	for {
		select {
		case ev, ok := <-r.Events():
			if !ok {
				break drain
			}
			switch ev.Event {
			case pyshim.EventRunStart:
				sawRunStart = true
			case pyshim.EventSuiteBuilt:
				sawSuiteBuilt = true
			case pyshim.EventTestEnd:
				sawTestEnd = true
			case pyshim.EventRunEnd:
				sawRunEnd = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for NDJSON events from a real Django run (run_start=%v suite_built=%v test_end=%v run_end=%v); stderr=%s",
				sawRunStart, sawSuiteBuilt, sawTestEnd, sawRunEnd, r.StderrSnapshot())
		}
	}

	if !sawRunStart {
		t.Errorf("never observed run_start from the real NDJSONRunner")
	}
	if !sawSuiteBuilt {
		t.Errorf("never observed suite_built from the real NDJSONRunner")
	}
	if !sawTestEnd {
		t.Errorf("never observed test_end from the real NDJSONRunner")
	}
	if !sawRunEnd {
		t.Errorf("never observed run_end from the real NDJSONRunner")
	}

	select {
	case <-r.Done():
	case <-time.After(15 * time.Second):
		t.Fatalf("timed out waiting for Done() after a real Django run")
	}

	if raw := r.StderrSnapshot(); len(raw) > 0 {
		t.Logf("raw stderr captured during the real run (diagnostic only): %s", raw)
	}
}

// createVenvWithDjango creates a scratch venv under venvDir (already
// outside the repo -- t.TempDir() resolves under the OS temp root) and
// pip-installs real Django into it. Skips (never fails) the test if venv
// creation or the pip install can't complete, e.g. no network access --
// this is an environment gap, not a code defect.
func createVenvWithDjango(t *testing.T, pythonExe, venvDir string) string {
	t.Helper()

	if out, err := exec.Command(pythonExe, "-m", "venv", venvDir).CombinedOutput(); err != nil {
		t.Skipf("could not create a scratch venv (%v): %s", err, out)
	}

	venvPython := venvPythonPath(venvDir)
	installCmd := exec.Command(venvPython, "-m", "pip", "install", "--quiet", "django")
	if out, err := installCmd.CombinedOutput(); err != nil {
		t.Skipf("could not pip install django into the scratch venv (network/pip unavailable?): %v: %s", err, out)
	}
	return venvPython
}

func venvPythonPath(venvDir string) string {
	if runtime.GOOS == "windows" {
		return filepath.Join(venvDir, "Scripts", "python.exe")
	}
	return filepath.Join(venvDir, "bin", "python")
}

const fixtureManagePy = `import os
import sys


def main():
    os.environ.setdefault("DJANGO_SETTINGS_MODULE", "djangoproj.settings")
    from django.core.management import execute_from_command_line

    execute_from_command_line(sys.argv)


if __name__ == "__main__":
    main()
`

const fixtureSettingsPy = `SECRET_KEY = "e2e-fixture-not-a-real-secret"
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

const fixtureTestsPy = `from django.test import SimpleTestCase


class SmokeTests(SimpleTestCase):
    def test_pass(self):
        self.assertEqual(1 + 1, 2)

    def test_fail(self):
        self.assertEqual(1 + 1, 3)
`

// writeFixtureDjangoProject generates a minimal, throwaway Django project
// (never committed to the repo -- written fresh into dir, normally
// t.TempDir()) with one passing and one failing test, enough to exercise
// run_start/suite_built/test_end/run_end through the real NDJSONRunner.
func writeFixtureDjangoProject(t *testing.T, dir string) {
	t.Helper()
	files := map[string]string{
		"manage.py":              fixtureManagePy,
		"djangoproj/__init__.py": "",
		"djangoproj/settings.py": fixtureSettingsPy,
		"testapp/__init__.py":    "",
		"testapp/tests.py":       fixtureTestsPy,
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
