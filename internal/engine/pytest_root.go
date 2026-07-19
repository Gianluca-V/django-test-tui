package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ErrPytestRootNotFound is returned by FindPytestRoot when dir has no
// pytest configuration marker and no recognizable test file/directory.
var ErrPytestRootNotFound = errors.New("no pytest project found in this directory")

// pytestRootMarkerFiles are checked, in order, for a pytest project root
// marker at dir -- pytest.ini / pyproject.toml / setup.cfg mirror the
// spec's engine-selection marker list (pytest.ini,
// pyproject[tool.pytest.ini_options], setup.cfg[tool:pytest]); tox.ini is
// also a long-standing pytest rootdir marker pytest itself recognizes
// (a [pytest] section in tox.ini). This is distinct from Django's
// manage.py-only FindProjectRoot (see discovery.FindProjectRoot).
var pytestRootMarkerFiles = []string{"pytest.ini", "pyproject.toml", "setup.cfg", "tox.ini"}

// FindPytestRoot checks whether dir itself looks like a pytest project
// root: at least one of pytest.ini/pyproject.toml/setup.cfg/tox.ini is
// present directly in dir, OR dir directly contains a recognizable pytest
// test file (test_*.py / *_test.py) or a "tests" subdirectory -- pytest's
// own rootdir algorithm accepts a bare test layout with no ini file at
// all. It checks ONLY the given directory (no upward search), mirroring
// discovery.FindProjectRoot's contract.
//
// This deliberately does NOT sniff the *contents* of pyproject.toml/
// setup.cfg/tox.ini for an actual [tool.pytest.ini_options]/[tool:pytest]/
// [pytest] section (the full engine-selection coexistence signal from the
// spec, distinguishing a real pytest config from an unrelated pyproject/
// setup.cfg used by some other tool) -- that refinement is PR4's job
// (task 4.1, the coexistence-prompt signal). PR3 only needs a root the
// pytest engine can be constructed and discover against directly (see
// this change's PR3 scope note: "pytest engine is constructible and
// discovers ... selection remains the PR1 single-engine wire until PR4").
func FindPytestRoot(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("engine: resolve pytest project dir %q: %w", dir, err)
	}

	for _, marker := range pytestRootMarkerFiles {
		if info, err := os.Stat(filepath.Join(abs, marker)); err == nil && !info.IsDir() {
			return abs, nil
		}
	}
	if hasPytestTestLayout(abs) {
		return abs, nil
	}
	return "", fmt.Errorf("engine: %s: %w", abs, ErrPytestRootNotFound)
}

// hasPytestTestLayout reports whether dir directly contains a "tests"
// subdirectory or a test_*.py/*_test.py file -- pytest's own default test
// file discovery pattern -- with no ini file present at all.
func hasPytestTestLayout(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() {
			if name == "tests" {
				return true
			}
			continue
		}
		if !strings.HasSuffix(name, ".py") {
			continue
		}
		if strings.HasPrefix(name, "test_") || strings.HasSuffix(name, "_test.py") {
			return true
		}
	}
	return false
}
