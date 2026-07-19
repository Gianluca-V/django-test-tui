package engine

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/gianluca-v/django-test-tui/internal/discovery"
)

// TestDetect_ManageOnly_AutoSelectsDjango covers the engine-selection
// requirement's "Django-only auto-select" scenario (spec:
// engine-selection): a project with manage.py and no other engine markers
// auto-selects the Django engine, no prompt. PR1 implements only the
// Django engine -- the pytest/coexistence/runner.yaml-override branches of
// engine-selection land in a later change (PR4); this test covers what PR1
// actually wires: Detect confirms the manage.py marker and returns Django.
func TestDetect_ManageOnly_AutoSelectsDjango(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "manage.py"), []byte("# manage.py\n"), 0o644); err != nil {
		t.Fatalf("write manage.py: %v", err)
	}

	got, err := Detect(dir)
	if err != nil {
		t.Fatalf("Detect() error = %v, want nil", err)
	}
	if got.Name() != "django" {
		t.Fatalf("Detect().Name() = %q, want %q", got.Name(), "django")
	}
}

// TestDetect_NoManagePy_ReturnsError covers the negative case: a directory
// with no manage.py has no engine PR1 can select (pytest detection is
// PR4), so Detect must fail loudly rather than silently picking Django.
func TestDetect_NoManagePy_ReturnsError(t *testing.T) {
	dir := t.TempDir()

	_, err := Detect(dir)
	if !errors.Is(err, discovery.ErrProjectNotFound) {
		t.Fatalf("Detect() error = %v, want it to wrap %v", err, discovery.ErrProjectNotFound)
	}
}
