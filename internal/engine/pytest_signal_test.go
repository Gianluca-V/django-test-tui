package engine

import "testing"

// TestHasRealPytestSignal_PytestIniAlone covers the spec's marker list: a
// bare pytest.ini is itself a real pytest signal regardless of content.
func TestHasRealPytestSignal_PytestIniAlone(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "pytest.ini", "[pytest]\n")

	if !HasRealPytestSignal(dir) {
		t.Error("HasRealPytestSignal() = false, want true for a bare pytest.ini")
	}
}

// TestHasRealPytestSignal_PyprojectWithSection covers pyproject.toml's
// [tool.pytest.ini_options] section as a real signal.
func TestHasRealPytestSignal_PyprojectWithSection(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "pyproject.toml", "[tool.poetry]\nname = \"x\"\n\n[tool.pytest.ini_options]\naddopts = \"-q\"\n")

	if !HasRealPytestSignal(dir) {
		t.Error("HasRealPytestSignal() = false, want true for pyproject.toml with [tool.pytest.ini_options]")
	}
}

// TestHasRealPytestSignal_PyprojectWithoutSection_False is the
// triangulating negative case: an unrelated pyproject.toml (e.g. a Poetry-
// only project) must NOT be treated as a pytest signal -- the section text
// itself, not mere file presence, is what distinguishes a real pytest
// config from any other tool's use of the same filename.
func TestHasRealPytestSignal_PyprojectWithoutSection_False(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "pyproject.toml", "[tool.poetry]\nname = \"x\"\n")

	if HasRealPytestSignal(dir) {
		t.Error("HasRealPytestSignal() = true, want false for a pyproject.toml with no pytest section")
	}
}

// TestHasRealPytestSignal_SetupCfgWithSection covers setup.cfg's
// [tool:pytest] section as a real signal.
func TestHasRealPytestSignal_SetupCfgWithSection(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "setup.cfg", "[metadata]\nname = x\n\n[tool:pytest]\naddopts = -q\n")

	if !HasRealPytestSignal(dir) {
		t.Error("HasRealPytestSignal() = false, want true for setup.cfg with [tool:pytest]")
	}
}

// TestHasRealPytestSignal_SetupCfgWithoutSection_False is the
// triangulating negative case for setup.cfg.
func TestHasRealPytestSignal_SetupCfgWithoutSection_False(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "setup.cfg", "[metadata]\nname = x\n")

	if HasRealPytestSignal(dir) {
		t.Error("HasRealPytestSignal() = true, want false for a setup.cfg with no [tool:pytest] section")
	}
}

// TestHasRealPytestSignal_BareConftestPyAlone_False covers the reconfirmed
// scope decision (obs #83): a bare conftest.py is deliberately never
// checked as a signal source.
func TestHasRealPytestSignal_BareConftestPyAlone_False(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "conftest.py", "import pytest\n")

	if HasRealPytestSignal(dir) {
		t.Error("HasRealPytestSignal() = true, want false -- a bare conftest.py is not a real pytest signal")
	}
}

// TestHasRealPytestSignal_EmptyDir_False is the baseline negative case.
func TestHasRealPytestSignal_EmptyDir_False(t *testing.T) {
	dir := t.TempDir()

	if HasRealPytestSignal(dir) {
		t.Error("HasRealPytestSignal() = true, want false for an empty directory")
	}
}
