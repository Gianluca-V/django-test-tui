package engine

import (
	"reflect"
	"strings"
	"testing"

	"github.com/gianluca-v/django-test-tui/internal/pyshim"
	"github.com/gianluca-v/django-test-tui/internal/runner"
)

func TestPytestInvocation_Args_RunPass(t *testing.T) {
	cfg := runner.Config{
		Extracted: &pyshim.Extracted{PackageName: "pytestshim_deadbeef"},
	}
	inv := PytestInvocation{}

	got := inv.Args(cfg)
	want := []string{
		"-m", "pytest",
		"-o", "addopts=",
		"-p", "pytestshim_deadbeef.plugin",
		"--capture=no",
		"-p", "no:terminalreporter",
		"--continue-on-collection-errors",
		"-q",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Args() = %v, want %v", got, want)
	}
}

func TestPytestInvocation_Args_CollectOnlyPass(t *testing.T) {
	cfg := runner.Config{
		Extracted: &pyshim.Extracted{PackageName: "pytestshim_deadbeef"},
	}
	inv := PytestInvocation{CollectOnly: true}

	got := inv.Args(cfg)
	want := []string{
		"-m", "pytest",
		"-o", "addopts=",
		"-p", "pytestshim_deadbeef.plugin",
		"--capture=no",
		"-p", "no:terminalreporter",
		"--continue-on-collection-errors",
		"--collect-only",
		"-q",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Args() = %v, want %v", got, want)
	}
}

func TestPytestInvocation_Args_WithSelectionAppendedLast(t *testing.T) {
	cfg := runner.Config{
		Extracted: &pyshim.Extracted{PackageName: "pytestshim_abc"},
		Selection: []string{"tests/test_x.py::test_one", "tests/test_y.py"},
	}
	inv := PytestInvocation{}

	got := inv.Args(cfg)
	want := []string{
		"-m", "pytest",
		"-o", "addopts=",
		"-p", "pytestshim_abc.plugin",
		"--capture=no",
		"-p", "no:terminalreporter",
		"--continue-on-collection-errors",
		"-q",
		"tests/test_x.py::test_one", "tests/test_y.py",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Args() = %v, want %v", got, want)
	}
}

// TestPytestInvocation_Args_PrependsInterpreterArgs mirrors
// TestConfig_Args_PrependsInterpreterArgs's Django regression coverage: the
// Windows-only `py -3` interpreter tier's prefix args must precede
// everything else, exactly like Django's Invocation.
func TestPytestInvocation_Args_PrependsInterpreterArgs(t *testing.T) {
	cfg := runner.Config{
		Extracted:       &pyshim.Extracted{PackageName: "pytestshim_abc"},
		InterpreterArgs: []string{"-3"},
	}
	inv := PytestInvocation{}

	got := inv.Args(cfg)
	if len(got) == 0 || got[0] != "-3" {
		t.Fatalf("Args()[0] = %v, want InterpreterArgs prepended first: %v", got, got)
	}
}

func TestPytestInvocation_Env_BlanksPytestAddoptsAndPatchesPYTHONPATH(t *testing.T) {
	cfg := runner.Config{
		Extracted: &pyshim.Extracted{Dir: `C:\tmp\shimdir`},
		BaseEnv: []string{
			"PATH=/usr/bin",
			"PYTEST_ADDOPTS=-n auto",
			"DJANGO_SETTINGS_MODULE=should.pass.through",
		},
	}
	inv := PytestInvocation{}

	got := inv.Env(cfg)

	var sawBlankAddopts, sawPath, sawSettings bool
	for _, kv := range got {
		switch {
		case kv == "PYTEST_ADDOPTS=":
			sawBlankAddopts = true
		case kv == "PATH=/usr/bin":
			sawPath = true
		case kv == "DJANGO_SETTINGS_MODULE=should.pass.through":
			sawSettings = true
		case strings.HasPrefix(kv, "PYTEST_ADDOPTS=") && kv != "PYTEST_ADDOPTS=":
			t.Fatalf("Env() leaked a non-blank PYTEST_ADDOPTS entry: %q (full env: %v)", kv, got)
		}
	}
	if !sawBlankAddopts {
		t.Errorf("Env() = %v, want a blanked PYTEST_ADDOPTS= entry", got)
	}
	if !sawPath {
		t.Errorf("Env() = %v, want PATH passed through unchanged", got)
	}
	if !sawSettings {
		t.Errorf("Env() = %v, want DJANGO_SETTINGS_MODULE passed through unchanged", got)
	}

	foundPythonPath := false
	for _, kv := range got {
		if strings.HasPrefix(kv, "PYTHONPATH=") && strings.Contains(kv, `C:\tmp\shimdir`) {
			foundPythonPath = true
		}
	}
	if !foundPythonPath {
		t.Errorf("Env() = %v, want PYTHONPATH patched to include the extracted shim dir", got)
	}
}

// TestPytestInvocation_Env_BlanksPytestAddoptsEvenWhenAbsentFromBaseEnv
// covers the collect-only pass's env too -- the design requires
// PYTEST_ADDOPTS blanked for BOTH invocations regardless of whether the
// ambient environment happened to set it.
func TestPytestInvocation_Env_BlanksPytestAddoptsEvenWhenAbsentFromBaseEnv(t *testing.T) {
	cfg := runner.Config{
		Extracted: &pyshim.Extracted{Dir: `C:\tmp\shimdir`},
		BaseEnv:   []string{"PATH=/usr/bin"},
	}
	inv := PytestInvocation{CollectOnly: true}

	got := inv.Env(cfg)

	found := false
	for _, kv := range got {
		if kv == "PYTEST_ADDOPTS=" {
			found = true
		}
	}
	if !found {
		t.Errorf("Env() = %v, want PYTEST_ADDOPTS= present even when BaseEnv never set it", got)
	}
}

func TestPytestInvocation_FallbackArgs(t *testing.T) {
	cfg := runner.Config{
		Selection: []string{"tests/test_x.py::test_one"},
	}
	inv := PytestInvocation{}

	got := inv.FallbackArgs(cfg)
	want := []string{"-m", "pytest", "-rA", "--tb=short", "tests/test_x.py::test_one"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("FallbackArgs() = %v, want %v", got, want)
	}
}

// TestPytestInvocation_ParseFallback_DelegatesToPytestTextparse proves the
// engine seam wires PytestInvocation's ParseFallback to
// textparse.ParsePytest (not Django's textparse.Parse) -- task 2b.7.
func TestPytestInvocation_ParseFallback_DelegatesToPytestTextparse(t *testing.T) {
	inv := PytestInvocation{}
	const output = `.
=========================== short test summary info ===========================
PASSED test_mod.py::test_a
1 passed in 0.01s
`
	got, err := inv.ParseFallback(strings.NewReader(output))
	if err != nil {
		t.Fatalf("ParseFallback() error = %v, want nil", err)
	}
	if got.Total != 1 || got.Passed != 1 {
		t.Fatalf("ParseFallback() = %+v, want Total=1 Passed=1 (pytest short-summary parsing, not Django's)", got)
	}
}

// TestPytestInvocation_SatisfiesRunnerInvocation is a compile-time-shaped
// assertion that PytestInvocation implements runner.Invocation, so
// engine.Pytest (or a future caller) can assign it directly.
func TestPytestInvocation_SatisfiesRunnerInvocation(t *testing.T) {
	var _ runner.Invocation = PytestInvocation{}
}
