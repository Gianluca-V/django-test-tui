package pyshim

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExtractPytest_ProducesRandomizedPackageNameUnderTempDir(t *testing.T) {
	ext, err := ExtractPytest()
	if err != nil {
		t.Fatalf("ExtractPytest() error = %v", err)
	}
	defer ext.Cleanup()

	if !strings.HasPrefix(ext.PackageName, "pytestshim_") {
		t.Errorf("PackageName = %q, want prefix %q", ext.PackageName, "pytestshim_")
	}
	if ext.PackageName == "pytestshim_" {
		t.Errorf("PackageName has no random suffix: %q", ext.PackageName)
	}

	pkgDir := filepath.Join(ext.Dir, ext.PackageName)
	info, err := os.Stat(pkgDir)
	if err != nil {
		t.Fatalf("extracted package dir missing: %v", err)
	}
	if !info.IsDir() {
		t.Fatalf("%s is not a directory", pkgDir)
	}
}

func TestExtractPytest_WritesKnownPluginSourceFiles(t *testing.T) {
	ext, err := ExtractPytest()
	if err != nil {
		t.Fatalf("ExtractPytest() error = %v", err)
	}
	defer ext.Cleanup()

	pkgDir := filepath.Join(ext.Dir, ext.PackageName)
	want := []string{"__init__.py", "plugin.py", "protocol.py", "capture.py", "precedence.py"}
	for _, name := range want {
		full := filepath.Join(pkgDir, name)
		info, err := os.Stat(full)
		if err != nil {
			t.Errorf("extracted plugin missing %s: %v", name, err)
			continue
		}
		if info.IsDir() {
			t.Errorf("%s extracted as a directory, want a file", name)
		}
	}
}

func TestExtractPytest_DoesNotEmbedPytestplugin_Tests(t *testing.T) {
	// The pytester-based test suite for the plugin itself
	// (py/pytestplugin_tests/) must never ship inside a target project's
	// PYTHONPATH -- mirrors how py/tests is deliberately excluded from
	// runnershim's shimFS (see embed.go).
	ext, err := ExtractPytest()
	if err != nil {
		t.Fatalf("ExtractPytest() error = %v", err)
	}
	defer ext.Cleanup()

	pkgDir := filepath.Join(ext.Dir, ext.PackageName)
	if _, err := os.Stat(filepath.Join(pkgDir, "pytestplugin_tests")); err == nil {
		t.Errorf("extracted plugin package unexpectedly contains pytestplugin_tests")
	}
}

// TestPytestPlugin_SharedModules_ByteIdenticalToRunnershim is the design's
// mandated byte-identity guard for the go:generate copy step (see design:
// "Capture reuse" -- "all three generated into both runnershim/ and
// pytestplugin/ from one shared source via a go:generate copy step; Go
// unit test asserts byte-identity"). Reads both copies straight off disk
// (not through the embed.FS, so a stale go:generate run that only updated
// the source tree but was never re-embedded still fails loudly at build
// time via go:embed itself, and this test independently catches source-
// tree drift regardless of embed state).
func TestPytestPlugin_SharedModules_ByteIdenticalToRunnershim(t *testing.T) {
	sharedFiles := []string{"protocol.py", "capture.py", "precedence.py"}

	for _, name := range sharedFiles {
		name := name
		t.Run(name, func(t *testing.T) {
			original, err := os.ReadFile(filepath.Join("py", "runnershim", name))
			if err != nil {
				t.Fatalf("read runnershim/%s: %v", name, err)
			}
			copy, err := os.ReadFile(filepath.Join("py", "pytestplugin", name))
			if err != nil {
				t.Fatalf("read pytestplugin/%s: %v", name, err)
			}
			if string(original) != string(copy) {
				t.Errorf("pytestplugin/%s has drifted from runnershim/%s -- rerun `go generate ./internal/pyshim/...`", name, name)
			}
		})
	}
}
