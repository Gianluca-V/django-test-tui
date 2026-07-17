package pyshim

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// findPythonInterpreter does a minimal version of the design's
// interpreter-resolution order (system python3, then python) sufficient
// for this smoke test. Full resolution-order logic lands in PR1c
// (internal/discovery); this is intentionally not that.
func findPythonInterpreter(t *testing.T) string {
	t.Helper()
	for _, name := range []string{"python3", "python"} {
		if path, err := exec.LookPath(name); err == nil {
			return path
		}
	}
	t.Skip("no python3/python interpreter found on PATH; skipping shim-importability smoke test")
	return ""
}

// TestExtract_ExtractedPackageIsImportableByPython is a cross-check that
// the Go-side extraction produces a real, importable Python package: it
// prepends Extracted.Dir to PYTHONPATH exactly as BuildPYTHONPATH does and
// asks a real Python interpreter to import the non-Django-dependent
// submodules. This does not require Django and does not spawn
// manage.py -- full runner.NDJSONRunner integration is exercised once
// process spawning exists (PR1b) against a fixture Django project.
func TestExtract_ExtractedPackageIsImportableByPython(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real-subprocess smoke test in -short mode")
	}
	python := findPythonInterpreter(t)

	ext, err := Extract()
	if err != nil {
		t.Fatalf("Extract() error = %v", err)
	}
	defer ext.Cleanup()

	pythonPath := BuildPYTHONPATH(os.Getenv("PYTHONPATH"), ext.Dir)

	script := ext.PackageName + ".protocol; import " +
		ext.PackageName + ".capture; import " +
		ext.PackageName + ".result"
	cmd := exec.Command(python, "-c", "import "+script)
	cmd.Env = append(os.Environ(), "PYTHONPATH="+pythonPath)
	cmd.Dir = filepath.Dir(ext.Dir)

	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("importing extracted shim package failed: %v\noutput:\n%s", err, out)
	}
}
