package runner

import (
	"reflect"
	"testing"

	"github.com/gianluca-v/django-test-tui/internal/pyshim"
)

func TestConfig_Args_FullSuite(t *testing.T) {
	cfg := Config{
		Extracted: &pyshim.Extracted{PackageName: "runnershim_deadbeef"},
	}
	got := cfg.Args()
	want := []string{"manage.py", "test", "--testrunner=runnershim_deadbeef.runner.NDJSONRunner", "-v0"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Args() = %v, want %v", got, want)
	}
}

func TestConfig_Args_WithSelection(t *testing.T) {
	cfg := Config{
		Extracted: &pyshim.Extracted{PackageName: "runnershim_deadbeef"},
		Selection: []string{"app.tests.TestCase.test_method"},
	}
	got := cfg.Args()
	want := []string{
		"manage.py", "test",
		"--testrunner=runnershim_deadbeef.runner.NDJSONRunner", "-v0",
		"app.tests.TestCase.test_method",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Args() = %v, want %v", got, want)
	}
}

func TestConfig_Args_MultiSelectionPreservesOrder(t *testing.T) {
	cfg := Config{
		Extracted: &pyshim.Extracted{PackageName: "runnershim_abc"},
		Selection: []string{"app.tests.A", "app.tests.B.test_x"},
	}
	got := cfg.Args()
	want := []string{
		"manage.py", "test",
		"--testrunner=runnershim_abc.runner.NDJSONRunner", "-v0",
		"app.tests.A", "app.tests.B.test_x",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Args() = %v, want %v", got, want)
	}
}

// TestConfig_Args_PrependsInterpreterArgs is a regression test for the
// carried-forward gap from PR1e: the Windows-only final `py -3` interpreter
// tier resolves an Interpreter{Path: "py", Args: ["-3"]}, but Config.Args()
// never surfaced those prefix args, so Spawn would invoke a bare `py`
// (missing "-3") instead of `py -3`. InterpreterArgs must be prepended
// before "manage.py", not appended after the selection.
func TestConfig_Args_PrependsInterpreterArgs(t *testing.T) {
	cfg := Config{
		Extracted:       &pyshim.Extracted{PackageName: "runnershim_deadbeef"},
		InterpreterArgs: []string{"-3"},
		Selection:       []string{"app.tests.TestCase.test_method"},
	}
	got := cfg.Args()
	want := []string{
		"-3",
		"manage.py", "test",
		"--testrunner=runnershim_deadbeef.runner.NDJSONRunner", "-v0",
		"app.tests.TestCase.test_method",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Args() = %v, want %v", got, want)
	}
}

// TestConfig_Args_EmptyInterpreterArgs_UnchangedFromBaseline triangulates
// the zero case: no InterpreterArgs (the common venv/system-python path)
// must produce exactly the same argv as before this fix.
func TestConfig_Args_EmptyInterpreterArgs_UnchangedFromBaseline(t *testing.T) {
	cfg := Config{Extracted: &pyshim.Extracted{PackageName: "runnershim_deadbeef"}}
	got := cfg.Args()
	want := []string{"manage.py", "test", "--testrunner=runnershim_deadbeef.runner.NDJSONRunner", "-v0"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Args() = %v, want %v", got, want)
	}
}

func TestConfig_Env_AddsPYTHONPATHWhenAbsent(t *testing.T) {
	cfg := Config{
		Extracted: &pyshim.Extracted{Dir: `C:\tmp\shimdir`},
		BaseEnv:   []string{"PATH=/usr/bin", "HOME=/home/x"},
	}
	got := cfg.Env()
	want := []string{"PATH=/usr/bin", "HOME=/home/x", `PYTHONPATH=C:\tmp\shimdir`}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Env() = %v, want %v", got, want)
	}
}

func TestConfig_Env_PrependsToExistingPYTHONPATH(t *testing.T) {
	cfg := Config{
		Extracted: &pyshim.Extracted{Dir: "/tmp/shimdir"},
		BaseEnv:   []string{"PATH=/usr/bin", "PYTHONPATH=/existing/path"},
	}
	got := cfg.Env()
	want := []string{
		"PATH=/usr/bin",
		"PYTHONPATH=" + pyshim.BuildPYTHONPATH("/existing/path", "/tmp/shimdir"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Env() = %v, want %v", got, want)
	}
}

// TestConfig_FallbackArgs_OmitsTestrunnerFlag covers the degraded fallback
// re-run's invocation (see design: "Fallback triggers" -> "invoking
// internal/runner/textparse"): the same selection, but WITHOUT the NDJSON
// --testrunner flag or -v0, so Django's default TextTestRunner produces
// plain text output for textparse.Parse.
func TestConfig_FallbackArgs_OmitsTestrunnerFlag(t *testing.T) {
	cfg := Config{Selection: []string{"app.tests.TestCase.test_method"}}
	got := cfg.FallbackArgs()
	want := []string{"manage.py", "test", "app.tests.TestCase.test_method"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("FallbackArgs() = %v, want %v", got, want)
	}
}

// TestConfig_FallbackArgs_PrependsInterpreterArgs triangulates the
// InterpreterArgs prepend behavior FallbackArgs shares with Args().
func TestConfig_FallbackArgs_PrependsInterpreterArgs(t *testing.T) {
	cfg := Config{InterpreterArgs: []string{"-3"}}
	got := cfg.FallbackArgs()
	want := []string{"-3", "manage.py", "test"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("FallbackArgs() = %v, want %v", got, want)
	}
}

// TestConfig_Env_NilExtracted_SkipsPYTHONPATHPatch covers the fallback
// re-run's Config: it never injects the NDJSON shim, so Extracted is nil --
// Env() must fall back to returning BaseEnv unchanged rather than
// dereferencing a nil Extracted (the normal live-run path always has a
// non-nil Extracted from pyshim.Extract()).
func TestConfig_Env_NilExtracted_SkipsPYTHONPATHPatch(t *testing.T) {
	cfg := Config{BaseEnv: []string{"PATH=/usr/bin", "PYTHONPATH=/existing/path"}}
	got := cfg.Env()
	want := []string{"PATH=/usr/bin", "PYTHONPATH=/existing/path"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Env() = %v, want %v (unchanged BaseEnv)", got, want)
	}
}

func TestConfig_Env_PassesThroughDjangoSettingsModuleUnchanged(t *testing.T) {
	cfg := Config{
		Extracted: &pyshim.Extracted{Dir: "/tmp/shimdir"},
		BaseEnv:   []string{"DJANGO_SETTINGS_MODULE=myproj.settings.prod"},
	}
	got := cfg.Env()
	found := false
	for _, kv := range got {
		if kv == "DJANGO_SETTINGS_MODULE=myproj.settings.prod" {
			found = true
		}
	}
	if !found {
		t.Fatalf("Env() = %v, want it to pass through DJANGO_SETTINGS_MODULE unchanged", got)
	}
}
