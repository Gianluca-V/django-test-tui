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
