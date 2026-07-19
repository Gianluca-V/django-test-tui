package engine

import (
	"io"
	"strings"

	"github.com/gianluca-v/django-test-tui/internal/pyshim"
	"github.com/gianluca-v/django-test-tui/internal/runner"
	"github.com/gianluca-v/django-test-tui/internal/runner/textparse"
)

// PytestInvocation implements runner.Invocation for pytest (see design:
// "Plugin injection" / "Env strategy"). Unlike Django's nil-Invocation
// default, pytest ALWAYS needs a non-nil Invocation -- there is no
// equivalent "verbatim body" to fall back to.
type PytestInvocation struct {
	// CollectOnly selects the discovery invocation shape (`--collect-only`)
	// instead of a normal run. The plugin's own hooks are gated on this
	// same distinction (session.config.option.collectonly) -- see
	// py/pytestplugin/plugin.go's pytest_collection_modifyitems /
	// pytest_collection_finish.
	CollectOnly bool
}

// Args builds the fixed pytest invocation argv (excluding the interpreter
// executable itself):
//
//	[<InterpreterArgs...>, "-m", "pytest", "-o", "addopts=",
//	 "-p", "<pkg>.plugin", "--capture=no", "-p", "no:terminalreporter",
//	 "--continue-on-collection-errors",
//	 <"--collect-only" if CollectOnly>, "-q", <selection...>]
//
// "-o addopts=" resets ini addopts FIRST -- before any other shim flag is
// appended -- so a project-supplied addopts (e.g. "-n auto", "--capture=fd")
// can never re-enable capture or introduce an unrecognized/conflicting flag
// (see design: "Plugin injection", the xdist -n auto UsageError rationale).
//
// "--continue-on-collection-errors" (added in PR2b, see design:
// "pytest_collectreport(report)" / task 2b.3) is REQUIRED for graceful
// degradation on a broken test module: without it, pytest aborts the
// entire run the instant one CollectReport fails ("Interrupted: N errors
// during collection"), silently discarding every OTHER already-collected
// test's result -- confirmed empirically against real pytest 9.1.1. With
// the flag, the broken module still produces its own synthesized error
// (via pytest_collectreport, see plugin.py), but every sibling module's
// tests still run and report normally.
func (p PytestInvocation) Args(c runner.Config) []string {
	extra := 9
	if p.CollectOnly {
		extra++
	}
	args := make([]string, 0, len(c.InterpreterArgs)+extra+len(c.Selection))
	args = append(args, c.InterpreterArgs...)
	args = append(args,
		"-m", "pytest",
		"-o", "addopts=",
		"-p", pytestPluginArg(c),
		"--capture=no",
		"-p", "no:terminalreporter",
		"--continue-on-collection-errors",
	)
	if p.CollectOnly {
		args = append(args, "--collect-only")
	}
	args = append(args, "-q")
	return append(args, c.Selection...)
}

// FallbackArgs builds the degraded fallback re-run invocation for
// pytest-textparse (see spec: "Capability: pytest-textparse"): "pytest -rA
// --tb=short" -- "-rA" reports every outcome (not just failures) in the
// "short test summary info" section, which is what ParseFallback consumes.
func (p PytestInvocation) FallbackArgs(c runner.Config) []string {
	args := make([]string, 0, len(c.InterpreterArgs)+3+len(c.Selection))
	args = append(args, c.InterpreterArgs...)
	args = append(args, "-m", "pytest", "-rA", "--tb=short")
	return append(args, c.Selection...)
}

// ParseFallback parses pytest's "-rA --tb=short" text output (see
// FallbackArgs) via textparse.ParsePytest, so the fallback UI
// (internal/ui/fallback) consumes pytest's degraded re-run through the
// same Summary/FailureDetail DTOs Django's own fallback path uses (see
// spec: "Capability: pytest-textparse").
func (p PytestInvocation) ParseFallback(r io.Reader) (textparse.Summary, error) {
	return textparse.ParsePytest(r)
}

// Env builds the full child process environment: BaseEnv with PYTHONPATH
// patched to prepend the extracted plugin's directory (identical mechanism
// to Django's djangoEnv, via pyshim.BuildPYTHONPATH), and PYTEST_ADDOPTS
// always blanked -- for BOTH the collect-only and run invocations -- since
// pytest prepends PYTEST_ADDOPTS independently of ini addopts, and the
// "-o addopts=" ini reset alone does not neutralize it (see design: "Env
// strategy").
func (p PytestInvocation) Env(c runner.Config) []string {
	out := make([]string, 0, len(c.BaseEnv)+2)
	existingPythonPath := ""
	for _, kv := range c.BaseEnv {
		switch {
		case strings.HasPrefix(kv, "PYTHONPATH="):
			existingPythonPath = strings.TrimPrefix(kv, "PYTHONPATH=")
		case strings.HasPrefix(kv, "PYTEST_ADDOPTS="):
			// Dropped -- re-added blank, unconditionally, below.
		default:
			out = append(out, kv)
		}
	}
	if c.Extracted != nil {
		out = append(out, "PYTHONPATH="+pyshim.BuildPYTHONPATH(existingPythonPath, c.Extracted.Dir))
	} else if existingPythonPath != "" {
		out = append(out, "PYTHONPATH="+existingPythonPath)
	}
	out = append(out, "PYTEST_ADDOPTS=")
	return out
}

// pytestPluginArg builds the "-p" value pointing at the extracted plugin
// package's "plugin" submodule, e.g. "pytestshim_deadbeef.plugin".
func pytestPluginArg(c runner.Config) string {
	return c.Extracted.PackageName + ".plugin"
}
