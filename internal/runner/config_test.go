package runner

import (
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/gianluca-v/django-test-tui/internal/pyshim"
	"github.com/gianluca-v/django-test-tui/internal/runner/textparse"
)

func TestConfig_Args_FullSuite(t *testing.T) {
	cfg := Config{
		Extracted: &pyshim.Extracted{PackageName: "runnershim_deadbeef"},
	}
	got := cfg.Args()
	want := []string{"manage.py", "test", "--testrunner=runnershim_deadbeef.runner.NDJSONRunner", "-v0", "--noinput"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Args() = %v, want %v", got, want)
	}
}

// TestConfig_Args_CustomEntrypoint proves a non-empty Entrypoint replaces
// the default "manage.py" script argument in both the live and fallback
// argv -- the mechanism that lets a project whose Django entrypoint is a
// hand-rolled main.py be run (see discovery.ResolveProject).
func TestConfig_Args_CustomEntrypoint(t *testing.T) {
	cfg := Config{
		Extracted:       &pyshim.Extracted{PackageName: "runnershim_deadbeef"},
		Entrypoint:      "main.py",
		InterpreterArgs: []string{"-3"},
		Selection:       []string{"tests.test_orders"},
	}

	gotArgs := cfg.Args()
	wantArgs := []string{"-3", "main.py", "test", "--testrunner=runnershim_deadbeef.runner.NDJSONRunner", "-v0", "--noinput", "tests.test_orders"}
	if !reflect.DeepEqual(gotArgs, wantArgs) {
		t.Errorf("Args() = %v, want %v", gotArgs, wantArgs)
	}

	gotFallback := cfg.FallbackArgs()
	wantFallback := []string{"-3", "main.py", "test", "--noinput", "tests.test_orders"}
	if !reflect.DeepEqual(gotFallback, wantFallback) {
		t.Errorf("FallbackArgs() = %v, want %v", gotFallback, wantFallback)
	}
}

// TestConfig_Args_ExtraArgs proves django.test_args (e.g. --keepdb) are
// appended after the runner's own flags and before the selection, in both
// the live and fallback argv.
func TestConfig_Args_ExtraArgs(t *testing.T) {
	cfg := Config{
		Extracted: &pyshim.Extracted{PackageName: "runnershim_deadbeef"},
		ExtraArgs: []string{"--keepdb"},
		Selection: []string{"app.tests.A"},
	}
	gotArgs := cfg.Args()
	wantArgs := []string{"manage.py", "test", "--testrunner=runnershim_deadbeef.runner.NDJSONRunner", "-v0", "--noinput", "--keepdb", "app.tests.A"}
	if !reflect.DeepEqual(gotArgs, wantArgs) {
		t.Errorf("Args() = %v, want %v", gotArgs, wantArgs)
	}
	gotFallback := cfg.FallbackArgs()
	wantFallback := []string{"manage.py", "test", "--noinput", "--keepdb", "app.tests.A"}
	if !reflect.DeepEqual(gotFallback, wantFallback) {
		t.Errorf("FallbackArgs() = %v, want %v", gotFallback, wantFallback)
	}
}

// TestConfig_Args_Coverage proves a coverage-enabled Config wraps the whole
// `manage.py test ...` command in `python -m coverage run --data-file=<f>`,
// adding --parallel-mode when the run is parallel -- while the fallback argv
// (which never measures coverage) is left unwrapped.
func TestConfig_Args_Coverage(t *testing.T) {
	cfg := Config{
		Extracted: &pyshim.Extracted{PackageName: "runnershim_deadbeef"},
		Coverage:  &CoverageConfig{DataFile: "/tmp/cov.data", ParallelMode: true},
		Selection: []string{"app.tests.A"},
	}
	gotArgs := cfg.Args()
	wantArgs := []string{
		"-m", "coverage", "run", "--data-file=/tmp/cov.data", "--parallel-mode",
		"manage.py", "test", "--testrunner=runnershim_deadbeef.runner.NDJSONRunner", "-v0", "--noinput", "app.tests.A",
	}
	if !reflect.DeepEqual(gotArgs, wantArgs) {
		t.Errorf("Args() = %v, want %v", gotArgs, wantArgs)
	}

	// Serial coverage omits --parallel-mode.
	serial := Config{
		Extracted: &pyshim.Extracted{PackageName: "runnershim_deadbeef"},
		Coverage:  &CoverageConfig{DataFile: "/tmp/cov.data"},
	}
	if got := serial.Args(); reflect.DeepEqual(got, gotArgs) || !containsSeq(got, []string{"-m", "coverage", "run", "--data-file=/tmp/cov.data", "manage.py"}) {
		t.Errorf("serial coverage Args() = %v, want a `coverage run` wrap WITHOUT --parallel-mode", got)
	}

	// The fallback re-run never wraps in coverage.
	if got := cfg.FallbackArgs(); containsSeq(got, []string{"coverage"}) {
		t.Errorf("FallbackArgs() = %v, want NO coverage wrap", got)
	}
}

// containsSeq reports whether sub appears as a contiguous subsequence of s.
func containsSeq(s, sub []string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		match := true
		for j := range sub {
			if s[i+j] != sub[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func TestConfig_Args_WithSelection(t *testing.T) {
	cfg := Config{
		Extracted: &pyshim.Extracted{PackageName: "runnershim_deadbeef"},
		Selection: []string{"app.tests.TestCase.test_method"},
	}
	got := cfg.Args()
	want := []string{
		"manage.py", "test",
		"--testrunner=runnershim_deadbeef.runner.NDJSONRunner", "-v0", "--noinput",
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
		"--testrunner=runnershim_abc.runner.NDJSONRunner", "-v0", "--noinput",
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
		"--testrunner=runnershim_deadbeef.runner.NDJSONRunner", "-v0", "--noinput",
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
	want := []string{"manage.py", "test", "--testrunner=runnershim_deadbeef.runner.NDJSONRunner", "-v0", "--noinput"}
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
	want := []string{"manage.py", "test", "--noinput", "app.tests.TestCase.test_method"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("FallbackArgs() = %v, want %v", got, want)
	}
}

// TestConfig_FallbackArgs_PrependsInterpreterArgs triangulates the
// InterpreterArgs prepend behavior FallbackArgs shares with Args().
func TestConfig_FallbackArgs_PrependsInterpreterArgs(t *testing.T) {
	cfg := Config{InterpreterArgs: []string{"-3"}}
	got := cfg.FallbackArgs()
	want := []string{"-3", "manage.py", "test", "--noinput"}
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

// TestConfig_Args_FallbackArgs_Env_NilInvocation_ByteIdenticalToDjangoBaseline
// is the MANDATORY zero-behavior regression guard for the runner.Invocation
// seam (see design: "Argv generalization" -- nil Invocation MUST reproduce
// today's Django argv/env body byte-for-byte). It captures the EXACT
// pre-seam output of Args()/FallbackArgs()/Env() for a fixed Config with
// InterpreterArgs, a Selection, and an existing PYTHONPATH entry (the
// richest baseline already covered individually above) and re-asserts it
// against the post-seam Config{Invocation: nil}, proving the refactor that
// introduces Invocation delegation changes NOTHING about Django's existing
// behavior. [JD-tagged: mandatory apply-time regression proof, see
// sdd/pytest-engine/tasks Phase 1.1.]
func TestConfig_Args_FallbackArgs_Env_NilInvocation_ByteIdenticalToDjangoBaseline(t *testing.T) {
	cfg := Config{
		Extracted:       &pyshim.Extracted{PackageName: "runnershim_deadbeef", Dir: "/tmp/shimdir"},
		Selection:       []string{"app.tests.TestCase.test_method"},
		InterpreterArgs: []string{"-3"},
		BaseEnv:         []string{"PATH=/usr/bin", "PYTHONPATH=/existing/path"},
		Invocation:      nil, // the seam's zero-behavior contract under test
	}

	wantArgs := []string{
		"-3",
		"manage.py", "test",
		"--testrunner=runnershim_deadbeef.runner.NDJSONRunner", "-v0", "--noinput",
		"app.tests.TestCase.test_method",
	}
	if got := cfg.Args(); !reflect.DeepEqual(got, wantArgs) {
		t.Fatalf("Args() = %v, want byte-identical pre-seam Django body %v", got, wantArgs)
	}

	wantFallbackArgs := []string{"-3", "manage.py", "test", "--noinput", "app.tests.TestCase.test_method"}
	if got := cfg.FallbackArgs(); !reflect.DeepEqual(got, wantFallbackArgs) {
		t.Fatalf("FallbackArgs() = %v, want byte-identical pre-seam Django body %v", got, wantFallbackArgs)
	}

	wantEnv := []string{
		"PATH=/usr/bin",
		"PYTHONPATH=" + pyshim.BuildPYTHONPATH("/existing/path", "/tmp/shimdir"),
	}
	if got := cfg.Env(); !reflect.DeepEqual(got, wantEnv) {
		t.Fatalf("Env() = %v, want byte-identical pre-seam Django body %v", got, wantEnv)
	}
}

// fakeInvocation is a minimal runner.Invocation stub used to prove
// Config.Args/FallbackArgs/Env/ParseFallback delegate to a non-nil
// Invocation instead of always running the built-in Django body.
type fakeInvocation struct{}

func (fakeInvocation) Args(Config) []string         { return []string{"fake-args"} }
func (fakeInvocation) FallbackArgs(Config) []string { return []string{"fake-fallback-args"} }
func (fakeInvocation) Env(Config) []string          { return []string{"FAKE=1"} }
func (fakeInvocation) ParseFallback(r io.Reader) (textparse.Summary, error) {
	return textparse.Summary{Total: 42}, nil
}

func TestConfig_Args_DelegatesToNonNilInvocation(t *testing.T) {
	cfg := Config{Invocation: fakeInvocation{}}
	got := cfg.Args()
	want := []string{"fake-args"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Args() = %v, want %v (delegated to Invocation)", got, want)
	}
}

func TestConfig_FallbackArgs_DelegatesToNonNilInvocation(t *testing.T) {
	cfg := Config{Invocation: fakeInvocation{}}
	got := cfg.FallbackArgs()
	want := []string{"fake-fallback-args"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("FallbackArgs() = %v, want %v (delegated to Invocation)", got, want)
	}
}

func TestConfig_Env_DelegatesToNonNilInvocation(t *testing.T) {
	cfg := Config{Invocation: fakeInvocation{}}
	got := cfg.Env()
	want := []string{"FAKE=1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Env() = %v, want %v (delegated to Invocation)", got, want)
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

// TestConfig_ParseFallback_NilInvocation_DelegatesToDjangoTextparse covers
// the ParseFallback seam's zero-behavior default (task 2b.7, see design:
// "pytest-native fallback textparse"): a nil Invocation must parse via
// textparse.Parse (Django's own TextTestRunner format), unchanged from
// SpawnFallback's pre-seam behavior of calling textparse.Parse directly.
func TestConfig_ParseFallback_NilInvocation_DelegatesToDjangoTextparse(t *testing.T) {
	cfg := Config{}
	const djangoOutput = "Ran 1 tests in 0.001s\n\nOK\n"

	got, err := cfg.ParseFallback(strings.NewReader(djangoOutput))
	if err != nil {
		t.Fatalf("ParseFallback() error = %v, want nil", err)
	}
	want, wantErr := textparse.Parse(strings.NewReader(djangoOutput))
	if wantErr != nil {
		t.Fatalf("textparse.Parse() (reference) error = %v, want nil", wantErr)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseFallback() = %+v, want byte-identical Django body %+v", got, want)
	}
}

// TestConfig_ParseFallback_NilInvocation_SurfacesErrSummaryNotFound proves
// the nil-Invocation default still surfaces textparse.ErrSummaryNotFound
// unchanged, e.g. output that never produced a recognizable report.
func TestConfig_ParseFallback_NilInvocation_SurfacesErrSummaryNotFound(t *testing.T) {
	cfg := Config{}
	_, err := cfg.ParseFallback(strings.NewReader("not a recognizable report"))
	if !errors.Is(err, textparse.ErrSummaryNotFound) {
		t.Fatalf("ParseFallback() error = %v, want textparse.ErrSummaryNotFound", err)
	}
}

func TestConfig_ParseFallback_DelegatesToNonNilInvocation(t *testing.T) {
	cfg := Config{Invocation: fakeInvocation{}}
	got, err := cfg.ParseFallback(strings.NewReader("irrelevant"))
	if err != nil {
		t.Fatalf("ParseFallback() error = %v, want nil", err)
	}
	if got.Total != 42 {
		t.Fatalf("ParseFallback() = %+v, want the fake Invocation's Summary{Total: 42}", got)
	}
}
