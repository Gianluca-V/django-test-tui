package textparse

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// TestParse_RealDjangoDefaultTextOutput validates the regex-based parser's
// assumptions against REAL Django/unittest text output (not a hand-authored
// golden sample) -- scratch venv, real Django install, a minimal fixture
// project with one passing and one failing test, run via plain
// `manage.py test` (no --testrunner override, so Django's default
// TextTestRunner produces the exact text this package is meant to parse;
// see design: "Fallback triggers" -> "internal/runner/textparse").
func TestParse_RealDjangoDefaultTextOutput(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real Django textparse validation in -short mode")
	}

	pythonExe := findTextparsePython(t)

	venvDir := t.TempDir()
	venvPython := createVenvWithDjangoForTextparse(t, pythonExe, venvDir)

	projectDir := t.TempDir()
	writeFixtureDjangoProjectForTextparse(t, projectDir)

	cmd := exec.Command(venvPython, "manage.py", "test")
	cmd.Dir = projectDir
	cmd.Env = append(os.Environ(), "DJANGO_SETTINGS_MODULE=djangoproj.settings")

	var combined bytes.Buffer
	cmd.Stdout = &combined
	cmd.Stderr = &combined // Django's default TextTestRunner writes its report to stderr
	_ = cmd.Run()          // non-zero exit is expected (one failing test); ignore the error

	summary, err := Parse(&combined)
	if err != nil {
		t.Fatalf("Parse(real Django output) error = %v; raw output:\n%s", err, combined.String())
	}

	if summary.Total != 2 {
		t.Errorf("Total = %d, want 2; raw output:\n%s", summary.Total, combined.String())
	}
	if summary.Failed != 1 {
		t.Errorf("Failed = %d, want 1; raw output:\n%s", summary.Failed, combined.String())
	}
	if summary.Passed != 1 {
		t.Errorf("Passed = %d, want 1; raw output:\n%s", summary.Passed, combined.String())
	}
	if summary.OK {
		t.Errorf("OK = true, want false (one test fails)")
	}
	if len(summary.Failures) != 1 {
		t.Fatalf("Failures = %+v, want exactly 1 entry; raw output:\n%s", summary.Failures, combined.String())
	}
	if got := summary.Failures[0]; got.Kind != "FAIL" {
		t.Errorf("Failures[0].Kind = %q, want FAIL", got.Kind)
	}
}

func findTextparsePython(t *testing.T) string {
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
	t.Skip("no python interpreter found on PATH; skipping real Django textparse validation")
	return ""
}

func createVenvWithDjangoForTextparse(t *testing.T, pythonExe, venvDir string) string {
	t.Helper()
	if out, err := exec.Command(pythonExe, "-m", "venv", venvDir).CombinedOutput(); err != nil {
		t.Skipf("could not create a scratch venv (%v): %s", err, out)
	}
	venvPython := venvPythonPathForTextparse(venvDir)
	installCmd := exec.Command(venvPython, "-m", "pip", "install", "--quiet", "django")
	if out, err := installCmd.CombinedOutput(); err != nil {
		t.Skipf("could not pip install django into the scratch venv (network/pip unavailable?): %v: %s", err, out)
	}
	return venvPython
}

func venvPythonPathForTextparse(venvDir string) string {
	if runtime.GOOS == "windows" {
		return filepath.Join(venvDir, "Scripts", "python.exe")
	}
	return filepath.Join(venvDir, "bin", "python")
}

const textparseManagePy = `import os
import sys


def main():
    os.environ.setdefault("DJANGO_SETTINGS_MODULE", "djangoproj.settings")
    from django.core.management import execute_from_command_line

    execute_from_command_line(sys.argv)


if __name__ == "__main__":
    main()
`

const textparseSettingsPy = `SECRET_KEY = "textparse-fixture-not-a-real-secret"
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

const textparseTestsPy = `from django.test import SimpleTestCase


class SmokeTests(SimpleTestCase):
    def test_pass(self):
        self.assertEqual(1 + 1, 2)

    def test_fail(self):
        self.assertEqual(1 + 1, 3)
`

func writeFixtureDjangoProjectForTextparse(t *testing.T, dir string) {
	t.Helper()
	files := map[string]string{
		"manage.py":              textparseManagePy,
		"djangoproj/__init__.py": "",
		"djangoproj/settings.py": textparseSettingsPy,
		"testapp/__init__.py":    "",
		"testapp/tests.py":       textparseTestsPy,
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
