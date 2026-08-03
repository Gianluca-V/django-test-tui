package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/gianluca-v/django-test-tui/internal/pyshim"
)

// TestDjangoParallelE2E_RealShimUnderParallel is the regression guard for the
// NDJSONRunner.run_tests() `--parallel` fix (see runnershim/runner.py): our
// override of DiscoverRunner.run_tests must reproduce Django's own
// `suite.serialized_aliases`/`used_aliases` assignments, or a parallel run
// crashes with "AttributeError: 'ParallelTestSuite' object has no attribute
// 'serialized_aliases'" before a single test runs.
//
// It builds a scratch venv with real Django AND tblib (required for parallel,
// or Django silently falls back to serial), a fixture project with two apps,
// and spawns a genuine `manage.py test --parallel=2` through the real Spawn(),
// asserting the run reaches run_end with the correct aggregate counts.
func TestDjangoParallelE2E_RealShimUnderParallel(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real Django --parallel end-to-end test in -short mode")
	}

	pythonExe := findSmokeTestPython(t)

	venvDir := t.TempDir()
	venvPython := createVenvWithDjango(t, pythonExe, venvDir)
	// Parallel execution needs tblib to pickle tracebacks back to the parent;
	// without it Django silently runs serially, defeating this test.
	if out, err := exec.Command(venvPython, "-m", "pip", "install", "--quiet", "tblib").CombinedOutput(); err != nil {
		t.Skipf("could not pip install tblib into the scratch venv: %v: %s", err, out)
	}

	projectDir := t.TempDir()
	writeFixtureParallelProject(t, projectDir)

	extracted, err := pyshim.Extract()
	if err != nil {
		t.Fatalf("pyshim.Extract() error = %v", err)
	}
	defer extracted.Cleanup()

	cfg := Config{
		Extracted: extracted,
		BaseEnv:   os.Environ(),
		ExtraArgs: []string{"--parallel=2"},
	}

	r, err := Spawn(context.Background(), venvPython, projectDir, cfg)
	if err != nil {
		t.Fatalf("Spawn() error = %v", err)
	}

	var runEnd *pyshim.Event
	testEnds := 0
	deadline := time.After(120 * time.Second)
drain:
	for {
		select {
		case ev, ok := <-r.Events():
			if !ok {
				break drain
			}
			switch ev.Event {
			case pyshim.EventTestEnd:
				testEnds++
			case pyshim.EventRunEnd:
				e := ev
				runEnd = &e
			}
		case <-deadline:
			t.Fatalf("timed out waiting for a real --parallel run (test_ends=%d run_end=%v); stderr=%s",
				testEnds, runEnd != nil, r.StderrSnapshot())
		}
	}

	if runEnd == nil {
		t.Fatalf("never observed run_end under --parallel=2 (the serialized_aliases fix regressed?); stderr=%s", r.StderrSnapshot())
	}
	// Fixture has 3 passing + 1 failing test across two apps.
	if runEnd.Passed != 3 || runEnd.Failed != 1 {
		t.Errorf("run_end counts = passed:%d failed:%d, want passed:3 failed:1", runEnd.Passed, runEnd.Failed)
	}
	if testEnds != 4 {
		t.Errorf("test_end events = %d, want 4 (one per test)", testEnds)
	}
}

const fixtureParallelAppATests = `from django.test import SimpleTestCase


class ATests(SimpleTestCase):
    def test_a1(self):
        self.assertEqual(1 + 1, 2)

    def test_a2(self):
        self.assertEqual(2 + 2, 4)
`

const fixtureParallelAppBTests = `from django.test import SimpleTestCase


class BTests(SimpleTestCase):
    def test_b1(self):
        self.assertEqual(1 + 1, 2)

    def test_b2(self):
        self.assertEqual(1 + 1, 3)  # intentional failure
`

const fixtureParallelSettings = `SECRET_KEY = "e2e-parallel-fixture-not-a-real-secret"
DEBUG = True
INSTALLED_APPS = [
    "django.contrib.contenttypes",
    "django.contrib.auth",
    "appa",
    "appb",
]
DATABASES = {
    "default": {
        "ENGINE": "django.db.backends.sqlite3",
        "NAME": ":memory:",
    }
}
USE_TZ = True
`

// writeFixtureParallelProject generates a throwaway Django project with two
// apps (4 tests, 3 passing + 1 failing) -- enough to exercise the parallel
// worker/replay path through the real NDJSONRunner.
func writeFixtureParallelProject(t *testing.T, dir string) {
	t.Helper()
	files := map[string]string{
		"manage.py":              fixtureManagePy,
		"djangoproj/__init__.py": "",
		"djangoproj/settings.py": fixtureParallelSettings,
		"appa/__init__.py":       "",
		"appa/tests.py":          fixtureParallelAppATests,
		"appb/__init__.py":       "",
		"appb/tests.py":          fixtureParallelAppBTests,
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
