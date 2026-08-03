package discovery

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// writeProjectFile creates dir/name with content, failing the test on error.
func writeProjectFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

// mainPyEntrypoint is a minimal hand-rolled Django entrypoint: it calls
// execute_from_command_line, the signal content-based auto-detection keys on.
const mainPyEntrypoint = "import sys\nfrom django.core.management import execute_from_command_line\nexecute_from_command_line(sys.argv)\n"

func TestResolveProject_ManagePyTakesPriority(t *testing.T) {
	dir := t.TempDir()
	writeProjectFile(t, dir, "manage.py", "# manage.py\n")
	writeProjectFile(t, dir, "main.py", mainPyEntrypoint)

	root, entrypoint, err := ResolveProject(dir, "")
	if err != nil {
		t.Fatalf("ResolveProject() error = %v", err)
	}
	want, _ := filepath.Abs(dir)
	if root != want {
		t.Errorf("root = %q, want %q", root, want)
	}
	if entrypoint != "manage.py" {
		t.Errorf("entrypoint = %q, want %q (manage.py must win over main.py)", entrypoint, "manage.py")
	}
}

func TestResolveProject_ValidMainPyIsAcceptedWhenNoManagePy(t *testing.T) {
	dir := t.TempDir()
	writeProjectFile(t, dir, "main.py", mainPyEntrypoint)

	root, entrypoint, err := ResolveProject(dir, "")
	if err != nil {
		t.Fatalf("ResolveProject() error = %v", err)
	}
	if want, _ := filepath.Abs(dir); root != want {
		t.Errorf("root = %q, want %q", root, want)
	}
	if entrypoint != "main.py" {
		t.Errorf("entrypoint = %q, want %q", entrypoint, "main.py")
	}
}

// TestResolveProject_GenericMainPyIsRejected is the security-relevant
// triangulation: a main.py that does NOT call execute_from_command_line (a
// plain script from a non-Django project) must not be mistaken for a Django
// entrypoint.
func TestResolveProject_GenericMainPyIsRejected(t *testing.T) {
	dir := t.TempDir()
	writeProjectFile(t, dir, "main.py", "print('hello, this is not django')\n")

	_, _, err := ResolveProject(dir, "")
	if !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("ResolveProject() error = %v, want it to wrap ErrProjectNotFound", err)
	}
}

// TestResolveProject_ConfiguredEntrypointWins proves an explicit override is
// honored even when its content lacks the auto-detection signal (the user
// asked for this exact file, so no content gate applies) and even when a
// manage.py is also present.
func TestResolveProject_ConfiguredEntrypointWins(t *testing.T) {
	dir := t.TempDir()
	writeProjectFile(t, dir, "manage.py", "# manage.py\n")
	writeProjectFile(t, dir, "run.py", "# no signal here\n")

	_, entrypoint, err := ResolveProject(dir, "run.py")
	if err != nil {
		t.Fatalf("ResolveProject() error = %v", err)
	}
	if entrypoint != "run.py" {
		t.Errorf("entrypoint = %q, want configured override %q", entrypoint, "run.py")
	}
}

// TestResolveProject_ConfiguredButMissingIsHardError proves a configured
// entrypoint that does not exist is a loud error, never a silent fallback to
// manage.py auto-detection.
func TestResolveProject_ConfiguredButMissingIsHardError(t *testing.T) {
	dir := t.TempDir()
	writeProjectFile(t, dir, "manage.py", "# manage.py\n")

	_, _, err := ResolveProject(dir, "main.py")
	if !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("ResolveProject() error = %v, want it to wrap ErrProjectNotFound", err)
	}
}

func TestFindProjectRoot_ReturnsDirContainingManagePy(t *testing.T) {
	got, err := FindProjectRoot("testdata/project-with-manage-py")
	if err != nil {
		t.Fatalf("FindProjectRoot() error = %v", err)
	}
	want, _ := filepath.Abs("testdata/project-with-manage-py")
	if got != want {
		t.Errorf("FindProjectRoot() = %q, want %q", got, want)
	}
}

func TestFindProjectRoot_DoesNotWalkUpToAParentsManagePy(t *testing.T) {
	// Triangulation: a subdirectory with no manage.py of its own, whose
	// ancestor (testdata/project-nested) does have one. FindProjectRoot
	// checks only the given directory -- it is the caller's job to point
	// it at the right place (e.g. the directory the TUI was started in) --
	// so this must fail, not silently walk up and succeed.
	_, err := FindProjectRoot("testdata/project-nested/app1/subdir")
	if err == nil {
		t.Fatal("FindProjectRoot() error = nil, want ErrProjectNotFound (no walk-up)")
	}
	if !errors.Is(err, ErrProjectNotFound) {
		t.Errorf("FindProjectRoot() error = %v, want it to wrap ErrProjectNotFound", err)
	}
}

func TestFindProjectRoot_NoManagePyAnywhereReturnsActionableError(t *testing.T) {
	_, err := FindProjectRoot("testdata/project-without-manage-py")
	if err == nil {
		t.Fatal("FindProjectRoot() error = nil, want ErrProjectNotFound")
	}
	if !errors.Is(err, ErrProjectNotFound) {
		t.Errorf("FindProjectRoot() error = %v, want it to wrap ErrProjectNotFound", err)
	}
}
