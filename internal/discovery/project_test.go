package discovery

import (
	"errors"
	"path/filepath"
	"testing"
)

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
