package pyshim

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExtract_ProducesRandomizedPackageNameUnderTempDir(t *testing.T) {
	ext, err := Extract()
	if err != nil {
		t.Fatalf("Extract() error = %v", err)
	}
	defer ext.Cleanup()

	if !strings.HasPrefix(ext.PackageName, "runnershim_") {
		t.Errorf("PackageName = %q, want prefix %q", ext.PackageName, "runnershim_")
	}
	if ext.PackageName == "runnershim_" {
		t.Errorf("PackageName has no random suffix: %q", ext.PackageName)
	}

	if ext.Dir == "" {
		t.Fatal("Dir is empty")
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

func TestExtract_WritesKnownShimSourceFiles(t *testing.T) {
	ext, err := Extract()
	if err != nil {
		t.Fatalf("Extract() error = %v", err)
	}
	defer ext.Cleanup()

	pkgDir := filepath.Join(ext.Dir, ext.PackageName)
	wantFiles := []string{
		"__init__.py",
		"protocol.py",
		"capture.py",
		"result.py",
		"runner.py",
	}
	for _, name := range wantFiles {
		path := filepath.Join(pkgDir, name)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("extracted file %s missing or unreadable: %v", name, err)
			continue
		}
		if len(data) == 0 {
			t.Errorf("extracted file %s is empty", name)
		}
	}
}

func TestExtract_TwoCallsProduceDifferentPackageNamesAndDirs(t *testing.T) {
	ext1, err := Extract()
	if err != nil {
		t.Fatalf("Extract() #1 error = %v", err)
	}
	defer ext1.Cleanup()

	ext2, err := Extract()
	if err != nil {
		t.Fatalf("Extract() #2 error = %v", err)
	}
	defer ext2.Cleanup()

	if ext1.PackageName == ext2.PackageName {
		t.Errorf("two Extract() calls produced the same package name %q; must be unique per run", ext1.PackageName)
	}
	if ext1.Dir == ext2.Dir {
		t.Errorf("two Extract() calls produced the same temp dir %q; must be isolated per run", ext1.Dir)
	}
}

func TestExtract_CleanupRemovesTheTempDir(t *testing.T) {
	ext, err := Extract()
	if err != nil {
		t.Fatalf("Extract() error = %v", err)
	}

	dir := ext.Dir
	if err := ext.Cleanup(); err != nil {
		t.Fatalf("Cleanup() error = %v", err)
	}

	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("temp dir %s still exists after Cleanup(): stat err = %v", dir, err)
	}

	// Cleanup must be safe to call more than once.
	if err := ext.Cleanup(); err != nil {
		t.Errorf("second Cleanup() call returned error: %v", err)
	}
}

func TestExtractNamed_UsesGivenPrefixInsteadOfRunnershim(t *testing.T) {
	// internal/discovery reuses this same embed+extract mechanism for its
	// standalone ast-scan script (design: "reuses the extraction
	// mechanism"), under its own prefix -- never "runnershim_".
	ext, err := ExtractNamed(shimFS, shimPackageRoot, "astscan")
	if err != nil {
		t.Fatalf("ExtractNamed() error = %v", err)
	}
	defer ext.Cleanup()

	if !strings.HasPrefix(ext.PackageName, "astscan_") {
		t.Errorf("PackageName = %q, want prefix %q", ext.PackageName, "astscan_")
	}
	if ext.PackageName == "astscan_" {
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

func TestExtractNamed_TwoCallsWithSamePrefixProduceDifferentNames(t *testing.T) {
	ext1, err := ExtractNamed(shimFS, shimPackageRoot, "astscan")
	if err != nil {
		t.Fatalf("ExtractNamed() #1 error = %v", err)
	}
	defer ext1.Cleanup()

	ext2, err := ExtractNamed(shimFS, shimPackageRoot, "astscan")
	if err != nil {
		t.Fatalf("ExtractNamed() #2 error = %v", err)
	}
	defer ext2.Cleanup()

	if ext1.PackageName == ext2.PackageName {
		t.Errorf("two ExtractNamed() calls produced the same package name %q; must be unique per run", ext1.PackageName)
	}
}

func TestExtract_DirIsWhatPYTHONPATHShouldPrepend(t *testing.T) {
	// The design is explicit: PYTHONPATH must be prepended with the temp
	// directory CONTAINING the randomized package, never the bare package
	// name and never the package directory itself.
	ext, err := Extract()
	if err != nil {
		t.Fatalf("Extract() error = %v", err)
	}
	defer ext.Cleanup()

	pythonpath := BuildPYTHONPATH("", ext.Dir)
	if pythonpath != ext.Dir {
		t.Fatalf("BuildPYTHONPATH with Extracted.Dir = %q, want %q", pythonpath, ext.Dir)
	}

	// The package must actually be importable as `<pkgname>` once Dir is
	// on PYTHONPATH: i.e. Dir/PackageName/__init__.py must exist (not
	// Dir/__init__.py).
	initPy := filepath.Join(ext.Dir, ext.PackageName, "__init__.py")
	if _, err := os.Stat(initPy); err != nil {
		t.Errorf("expected importable package at %s: %v", initPy, err)
	}
}
