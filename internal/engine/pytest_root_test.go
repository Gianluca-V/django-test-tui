package engine

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func writeMarker(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

func TestFindPytestRoot_PytestIniMarker(t *testing.T) {
	dir := t.TempDir()
	writeMarker(t, dir, "pytest.ini", "[pytest]\n")

	got, err := FindPytestRoot(dir)
	if err != nil {
		t.Fatalf("FindPytestRoot() error = %v, want nil", err)
	}
	want, _ := filepath.Abs(dir)
	if got != want {
		t.Errorf("FindPytestRoot() = %q, want %q", got, want)
	}
}

func TestFindPytestRoot_PyprojectMarker(t *testing.T) {
	dir := t.TempDir()
	writeMarker(t, dir, "pyproject.toml", "[tool.pytest.ini_options]\n")

	if _, err := FindPytestRoot(dir); err != nil {
		t.Fatalf("FindPytestRoot() error = %v, want nil", err)
	}
}

func TestFindPytestRoot_SetupCfgMarker(t *testing.T) {
	dir := t.TempDir()
	writeMarker(t, dir, "setup.cfg", "[tool:pytest]\n")

	if _, err := FindPytestRoot(dir); err != nil {
		t.Fatalf("FindPytestRoot() error = %v, want nil", err)
	}
}

func TestFindPytestRoot_ToxIniMarker(t *testing.T) {
	dir := t.TempDir()
	writeMarker(t, dir, "tox.ini", "[pytest]\n")

	if _, err := FindPytestRoot(dir); err != nil {
		t.Fatalf("FindPytestRoot() error = %v, want nil", err)
	}
}

func TestFindPytestRoot_NoIniButHasTestFilesDirectory(t *testing.T) {
	dir := t.TempDir()
	writeMarker(t, dir, "test_something.py", "def test_it():\n    assert True\n")

	if _, err := FindPytestRoot(dir); err != nil {
		t.Fatalf("FindPytestRoot() error = %v, want nil (bare test_*.py is enough)", err)
	}
}

func TestFindPytestRoot_NoIniButHasTestsSubdirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "tests"), 0o755); err != nil {
		t.Fatalf("mkdir tests: %v", err)
	}

	if _, err := FindPytestRoot(dir); err != nil {
		t.Fatalf("FindPytestRoot() error = %v, want nil (a tests/ dir is enough)", err)
	}
}

func TestFindPytestRoot_NoMarkersAtAll_ReturnsError(t *testing.T) {
	dir := t.TempDir()

	_, err := FindPytestRoot(dir)
	if !errors.Is(err, ErrPytestRootNotFound) {
		t.Fatalf("FindPytestRoot() error = %v, want it to wrap %v", err, ErrPytestRootNotFound)
	}
}
