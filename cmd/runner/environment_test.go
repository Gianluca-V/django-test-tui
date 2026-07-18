package main

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/gianluca-v/django-test-tui/internal/environment"
)

// newFixtureProject creates a temp dir containing manage.py (so
// discovery.FindProjectRoot succeeds) plus a .venv layout matching goos,
// returning the temp dir and the expected venv executable path.
func newFixtureProject(t *testing.T, goos string) (dir, venvExe string) {
	t.Helper()
	dir = t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "manage.py"), []byte("# manage.py"), 0o644); err != nil {
		t.Fatal(err)
	}
	if goos == "windows" {
		venvExe = filepath.Join(dir, ".venv", "Scripts", "python.exe")
	} else {
		venvExe = filepath.Join(dir, ".venv", "bin", "python")
	}
	if err := os.MkdirAll(filepath.Dir(venvExe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(venvExe, []byte("placeholder"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, venvExe
}

// fakeEnvResolver is a test double for environment.Resolver -- used to
// unit-test resolveRunInterpreter's own branching logic without depending
// on whatever real Python interpreters happen to be on the host PATH
// (newEnvironmentResolver's LookPath is unoverridden real exec.LookPath in
// production, same as the retired discovery resolver).
type fakeEnvResolver struct {
	interps     []environment.Interpreter
	detectErr   error
	settings    []string
	settingsErr error
}

func (f fakeEnvResolver) Detect() ([]environment.Interpreter, error) { return f.interps, f.detectErr }
func (f fakeEnvResolver) SettingsModules() ([]string, error)         { return f.settings, f.settingsErr }

func TestProjectEnvironmentResolver_Detect_DelegatesToNewEnvironmentResolver(t *testing.T) {
	dir, venvExe := newFixtureProject(t, runtime.GOOS)

	r := projectEnvironmentResolver{dir: dir}
	got, err := r.Detect()
	if err != nil {
		t.Fatalf("Detect() error = %v", err)
	}
	// venv is always checked first and is always present in this fixture
	// -- assert on the first entry only, since the real host's PATH may
	// also contribute additional system python3/python entries this test
	// does not control.
	if len(got) == 0 || got[0].Path != venvExe || got[0].Source != "venv" {
		t.Fatalf("Detect()[0] = %+v, want the fixture's venv interpreter at %q", got, venvExe)
	}
}

func TestProjectEnvironmentResolver_Detect_PropagatesProjectNotFoundError(t *testing.T) {
	r := projectEnvironmentResolver{dir: t.TempDir()} // no manage.py
	if _, err := r.Detect(); err == nil {
		t.Fatal("Detect() error = nil, want an error (no manage.py in dir)")
	}
}

func TestProjectEnvironmentResolver_SettingsModules_DelegatesToNewEnvironmentResolver(t *testing.T) {
	dir, _ := newFixtureProject(t, runtime.GOOS)
	yaml := "django:\n  settings_module: \"fixture.settings\"\n"
	if err := os.WriteFile(filepath.Join(dir, "runner.yaml"), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}

	r := projectEnvironmentResolver{dir: dir}
	got, err := r.SettingsModules()
	if err != nil {
		t.Fatalf("SettingsModules() error = %v", err)
	}
	if len(got) != 1 || got[0] != "fixture.settings" {
		t.Fatalf("SettingsModules() = %v, want [\"fixture.settings\"]", got)
	}
}

func TestProjectEnvironmentResolver_SettingsModules_PropagatesProjectNotFoundError(t *testing.T) {
	r := projectEnvironmentResolver{dir: t.TempDir()} // no manage.py
	if _, err := r.SettingsModules(); err == nil {
		t.Fatal("SettingsModules() error = nil, want an error (no manage.py in dir)")
	}
}

func TestResolveRunInterpreter_UsesProfileInterpreterWhenSet(t *testing.T) {
	profile := environment.Profile{Interpreter: environment.Interpreter{Path: "/explicit/python", Args: []string{"-x"}, Source: "picked"}}

	got, err := resolveRunInterpreter(fakeEnvResolver{}, profile)
	if err != nil {
		t.Fatalf("resolveRunInterpreter() error = %v", err)
	}
	if !reflect.DeepEqual(got, profile.Interpreter) {
		t.Fatalf("resolveRunInterpreter() = %+v, want the profile's own interpreter %+v unchanged (Detect must not even be consulted)", got, profile.Interpreter)
	}
}

func TestResolveRunInterpreter_AutoDetectsWhenProfileEmpty(t *testing.T) {
	want := environment.Interpreter{Path: "/auto/python", Source: "venv"}
	resolver := fakeEnvResolver{interps: []environment.Interpreter{want, {Path: "/other/python", Source: "system (python3)"}}}

	got, err := resolveRunInterpreter(resolver, environment.Profile{})
	if err != nil {
		t.Fatalf("resolveRunInterpreter() error = %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("resolveRunInterpreter() = %+v, want the resolver's first (default) entry %+v", got, want)
	}
}

func TestResolveRunInterpreter_PropagatesDetectError(t *testing.T) {
	wantErr := errors.New("no interpreter found")
	resolver := fakeEnvResolver{detectErr: wantErr}

	if _, err := resolveRunInterpreter(resolver, environment.Profile{}); !errors.Is(err, wantErr) {
		t.Fatalf("resolveRunInterpreter() error = %v, want it to wrap %v", err, wantErr)
	}
}

func TestBuildBaseEnv_NoSettingsModule_ReturnsEnvUnchanged(t *testing.T) {
	base := []string{"PATH=/bin", "DJANGO_SETTINGS_MODULE=existing.settings"}
	got := buildBaseEnv(base, "")
	if !reflect.DeepEqual(got, base) {
		t.Fatalf("buildBaseEnv(base, \"\") = %v, want base unchanged: %v", got, base)
	}
}

func TestBuildBaseEnv_WithSettingsModule_OverridesExistingValue(t *testing.T) {
	base := []string{"PATH=/bin", "DJANGO_SETTINGS_MODULE=existing.settings", "OTHER=1"}
	got := buildBaseEnv(base, "override.settings")

	want := []string{"PATH=/bin", "OTHER=1", "DJANGO_SETTINGS_MODULE=override.settings"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("buildBaseEnv() = %v, want %v", got, want)
	}
}

func TestBuildBaseEnv_WithSettingsModule_AppendsWhenAbsent(t *testing.T) {
	base := []string{"PATH=/bin"}
	got := buildBaseEnv(base, "picked.settings")

	want := []string{"PATH=/bin", "DJANGO_SETTINGS_MODULE=picked.settings"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("buildBaseEnv() = %v, want %v", got, want)
	}
}
