package engine

import (
	"errors"
	"testing"

	"github.com/gianluca-v/django-test-tui/internal/discovery"
)

// TestDetect_ManageOnly_AutoSelectsDjango covers the engine-selection
// requirement's "Django-only auto-select" scenario (spec:
// engine-selection): a project with manage.py and no pytest config signal
// auto-selects the Django engine, no prompt (Coexistence: false).
func TestDetect_ManageOnly_AutoSelectsDjango(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "manage.py", "# manage.py\n")

	got, err := Detect(dir, "")
	if err != nil {
		t.Fatalf("Detect() error = %v, want nil", err)
	}
	if got.Coexistence {
		t.Fatal("Detect().Coexistence = true, want false for a manage.py-only project")
	}
	if got.Engine == nil || got.Engine.Name() != "django" {
		t.Fatalf("Detect().Engine = %+v, want django", got.Engine)
	}
}

// TestDetect_PytestConfigOnly_AutoSelectsPytest covers the "pytest-only
// auto-select" scenario: a project with a real pytest config signal and no
// manage.py auto-selects the pytest engine, no prompt.
func TestDetect_PytestConfigOnly_AutoSelectsPytest(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "pytest.ini", "[pytest]\n")

	got, err := Detect(dir, "")
	if err != nil {
		t.Fatalf("Detect() error = %v, want nil", err)
	}
	if got.Coexistence {
		t.Fatal("Detect().Coexistence = true, want false for a pytest-only project")
	}
	if got.Engine == nil || got.Engine.Name() != "pytest" {
		t.Fatalf("Detect().Engine = %+v, want pytest", got.Engine)
	}
}

// TestDetect_ManageAndRealPytestConfig_Coexistence covers the "Coexistence
// prompt" scenario: manage.py AND a real pytest config signal (here,
// pyproject.toml's [tool.pytest.ini_options] section) together must leave
// Engine nil and Coexistence true, so the caller shows the engine-picker
// screen instead of picking silently.
func TestDetect_ManageAndRealPytestConfig_Coexistence(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "manage.py", "# manage.py\n")
	writeFile(t, dir, "pyproject.toml", "[tool.pytest.ini_options]\naddopts = \"-q\"\n")

	got, err := Detect(dir, "")
	if err != nil {
		t.Fatalf("Detect() error = %v, want nil", err)
	}
	if !got.Coexistence {
		t.Fatal("Detect().Coexistence = false, want true for manage.py + a real pytest config section")
	}
	if got.Engine != nil {
		t.Fatalf("Detect().Engine = %+v, want nil when Coexistence is true", got.Engine)
	}
}

// TestDetect_ManageAndBareConftest_StaysDjango covers the reconfirmed scope
// decision (obs #83): a bare conftest.py alongside manage.py is too weak a
// signal on its own and must NOT trigger the coexistence prompt -- pytest-
// django projects conventionally ship both files even when pytest is the
// sole runner.
func TestDetect_ManageAndBareConftest_StaysDjango(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "manage.py", "# manage.py\n")
	writeFile(t, dir, "conftest.py", "import pytest\n")

	got, err := Detect(dir, "")
	if err != nil {
		t.Fatalf("Detect() error = %v, want nil", err)
	}
	if got.Coexistence {
		t.Fatal("Detect().Coexistence = true, want false -- a bare conftest.py must not trigger the picker")
	}
	if got.Engine == nil || got.Engine.Name() != "django" {
		t.Fatalf("Detect().Engine = %+v, want django", got.Engine)
	}
}

// TestDetect_NoMarkers_ReturnsError covers the negative case: a directory
// with neither engine's markers has no engine Detect can select, so it
// must fail loudly rather than silently defaulting to one.
func TestDetect_NoMarkers_ReturnsError(t *testing.T) {
	dir := t.TempDir()

	_, err := Detect(dir, "")
	if !errors.Is(err, discovery.ErrProjectNotFound) {
		t.Fatalf("Detect() error = %v, want it to wrap %v", err, discovery.ErrProjectNotFound)
	}
}

// TestDetect_ValidMainPyOnly_AutoSelectsDjango covers the manage.py-less
// deployment this change targets: a project whose only Django entrypoint is
// a main.py calling execute_from_command_line auto-selects Django, and the
// resulting engine carries no override (empty ManagePy -- auto-resolution
// found main.py on its own).
func TestDetect_ValidMainPyOnly_AutoSelectsDjango(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "main.py", "from django.core.management import execute_from_command_line\nexecute_from_command_line([])\n")

	got, err := Detect(dir, "")
	if err != nil {
		t.Fatalf("Detect() error = %v, want nil for a valid main.py project", err)
	}
	if got.Coexistence {
		t.Fatal("Detect().Coexistence = true, want false for a main.py-only Django project")
	}
	dj, ok := got.Engine.(Django)
	if !ok {
		t.Fatalf("Detect().Engine = %+v, want a Django engine", got.Engine)
	}
	if dj.ManagePy != "" {
		t.Errorf("Django.ManagePy = %q, want empty (auto-resolved main.py, no override)", dj.ManagePy)
	}
}

// TestDetect_ConfiguredManagePy_CarriesOverrideIntoEngine proves the
// django.manage_py override both makes an otherwise-undetectable entrypoint
// count as Django AND is threaded into the returned Django engine so its
// FindRoot/Entrypoint honor it.
func TestDetect_ConfiguredManagePy_CarriesOverrideIntoEngine(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "run.py", "# custom entrypoint, no auto-detect signal\n")

	got, err := Detect(dir, "run.py")
	if err != nil {
		t.Fatalf("Detect() error = %v, want nil with a configured entrypoint", err)
	}
	dj, ok := got.Engine.(Django)
	if !ok {
		t.Fatalf("Detect().Engine = %+v, want a Django engine", got.Engine)
	}
	if dj.ManagePy != "run.py" {
		t.Errorf("Django.ManagePy = %q, want %q", dj.ManagePy, "run.py")
	}
	if entry, err := dj.Entrypoint(dir); err != nil || entry != "run.py" {
		t.Errorf("Django.Entrypoint() = (%q, %v), want (%q, nil)", entry, err, "run.py")
	}
}
