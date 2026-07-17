package discovery

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ErrProjectNotFound is returned by FindProjectRoot when the given
// directory has no manage.py, per the "no project found" actionable
// state (spec: test-discovery, "No project found").
var ErrProjectNotFound = errors.New("no manage.py found in this directory")

// FindProjectRoot checks whether dir is a Django project root -- i.e.
// dir/manage.py exists as a regular file -- and returns dir's absolute
// path if so. It checks ONLY the given directory (no upward search):
// callers are responsible for pointing it at the right place (e.g. the
// directory the TUI was started in, or a configured project path).
func FindProjectRoot(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("discovery: resolve project dir %q: %w", dir, err)
	}
	info, err := os.Stat(filepath.Join(abs, "manage.py"))
	if err != nil || info.IsDir() {
		return "", fmt.Errorf("discovery: %s: %w", abs, ErrProjectNotFound)
	}
	return abs, nil
}
