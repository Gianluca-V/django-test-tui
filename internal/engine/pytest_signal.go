package engine

import (
	"os"
	"path/filepath"
	"strings"
)

// pytestConfigMarker names a file that MAY carry a real pytest config
// signal, and (for files that are shared with other tools) the section
// header text that must actually be present in it. An empty section means
// the file's mere presence is the signal (pytest.ini has no other use).
type pytestConfigMarker struct {
	file    string
	section string
}

// realPytestSignalMarkers mirrors the spec's engine-selection marker list
// exactly (pytest.ini / pyproject.toml [tool.pytest.ini_options] /
// setup.cfg [tool:pytest]) -- deliberately narrower than
// pytestRootMarkerFiles (which also accepts tox.ini and a bare test-file
// layout for FindPytestRoot's looser "can a Pytest engine be constructed
// here at all" question).
var realPytestSignalMarkers = []pytestConfigMarker{
	{file: "pytest.ini"},
	{file: "pyproject.toml", section: "[tool.pytest.ini_options]"},
	{file: "setup.cfg", section: "[tool:pytest]"},
}

// HasRealPytestSignal reports whether dir carries a REAL pytest
// configuration signal strong enough to trigger the engine-selection
// coexistence prompt alongside a manage.py (spec: engine-selection,
// "Coexistence prompt" / "Bare conftest.py alongside manage.py does not
// prompt"; scope decision, reconfirmed, obs #83). A bare conftest.py is
// deliberately never checked here -- pytest-django projects conventionally
// ship one even when pytest is the sole runner, so it is too weak a signal
// on its own.
//
// Deviation from the design's marker list: "pytest-django installed" and
// "DJANGO_SETTINGS_MODULE set inside pytest config" are NOT implemented as
// separate checks. The latter is subsumed -- any pytest.ini/
// [tool.pytest.ini_options]/[tool:pytest] section setting
// DJANGO_SETTINGS_MODULE already has that same section's presence detected
// below regardless of its contents. The former ("pytest-django installed")
// would require probing the target interpreter's site-packages, a
// capability this filesystem-only, interpreter-agnostic function does not
// have (Detect's contract takes only a directory) -- deferred, documented
// here as an explicit known gap rather than silently ignored.
func HasRealPytestSignal(dir string) bool {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	for _, marker := range realPytestSignalMarkers {
		path := filepath.Join(abs, marker.file)
		if marker.section == "" {
			if info, err := os.Stat(path); err == nil && !info.IsDir() {
				return true
			}
			continue
		}
		if fileContainsSection(path, marker.section) {
			return true
		}
	}
	return false
}

// fileContainsSection reports whether path exists and its content
// contains section verbatim -- a lightweight text-sniff (no TOML/INI
// parser dependency, matching FindPytestRoot's own file-presence-only
// philosophy) sufficient to distinguish a REAL
// [tool.pytest.ini_options]/[tool:pytest] section from an unrelated
// pyproject.toml/setup.cfg used by some other tool.
func fileContainsSection(path, section string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return strings.Contains(string(data), section)
}
