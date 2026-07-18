package runner

import (
	"strings"

	"github.com/gianluca-v/django-test-tui/internal/pyshim"
)

// Config describes one test run to spawn: which interpreter to launch (the
// caller is responsible for resolving the interpreter path, see
// internal/discovery, Phase 1c), the extracted shim to inject, and the
// selection to run.
type Config struct {
	// Extracted is the shim already written to disk (pyshim.Extract()).
	// Required.
	Extracted *pyshim.Extracted

	// Selection is the dotted-path test selection to pass to manage.py
	// test (e.g. "app.tests.TestCase.test_method"). Empty means the full
	// suite.
	Selection []string

	// InterpreterArgs are prefix args the resolved interpreter needs
	// before the script/module path -- e.g. ["-3"] for the Windows-only
	// final `py -3` interpreter tier (see
	// discovery.InterpreterResolver.Resolve). Spawn passes the
	// interpreter executable itself separately; Args() prepends these so
	// the full invocation becomes e.g. `py -3 manage.py test ...` instead
	// of a bare `py manage.py test ...` that silently drops the "-3".
	InterpreterArgs []string

	// BaseEnv is the environment to inherit before patching in
	// PYTHONPATH (e.g. os.Environ()). DJANGO_SETTINGS_MODULE, if present,
	// passes through unchanged -- Config never touches it.
	BaseEnv []string
}

// Args assembles the full test-run invocation argv (excluding the
// interpreter executable itself):
//
//	[<InterpreterArgs...>, "manage.py", "test", "--testrunner=<pkg>.NDJSONRunner", "-v0", <selection...>]
func (c Config) Args() []string {
	args := make([]string, 0, len(c.InterpreterArgs)+4+len(c.Selection))
	args = append(args, c.InterpreterArgs...)
	args = append(args,
		"manage.py",
		"test",
		"--testrunner="+pyshim.TestRunnerArg(c.Extracted.PackageName),
		"-v0",
	)
	return append(args, c.Selection...)
}

// Env builds the full child process environment: BaseEnv with PYTHONPATH
// patched to prepend the extracted shim's directory, preserving every
// other existing entry (including any existing PYTHONPATH value, via
// pyshim.BuildPYTHONPATH) unchanged. Every other variable -- notably
// DJANGO_SETTINGS_MODULE -- passes through untouched.
//
// A nil Extracted (the fallback re-run's Config never injects the NDJSON
// shim, see FallbackArgs) means there is no shim directory to prepend --
// Env() returns BaseEnv unchanged rather than dereferencing a nil pointer.
func (c Config) Env() []string {
	if c.Extracted == nil {
		out := make([]string, len(c.BaseEnv))
		copy(out, c.BaseEnv)
		return out
	}

	out := make([]string, 0, len(c.BaseEnv)+1)
	existingPythonPath := ""
	for _, kv := range c.BaseEnv {
		if strings.HasPrefix(kv, "PYTHONPATH=") {
			existingPythonPath = strings.TrimPrefix(kv, "PYTHONPATH=")
			continue
		}
		out = append(out, kv)
	}
	out = append(out, "PYTHONPATH="+pyshim.BuildPYTHONPATH(existingPythonPath, c.Extracted.Dir))
	return out
}

// FallbackArgs assembles the invocation argv for a degraded fallback
// re-run (see design: "Fallback triggers" -> "invoking
// internal/runner/textparse"): the same selection, but WITHOUT the NDJSON
// --testrunner flag -- Django's default TextTestRunner then produces plain
// text output for internal/runner/textparse.Parse to consume post-hoc.
// -v0 is deliberately not passed either, since the default verbosity (1) is
// what carries the FAIL:/ERROR: sections and per-test dots textparse relies
// on.
func (c Config) FallbackArgs() []string {
	args := make([]string, 0, len(c.InterpreterArgs)+2+len(c.Selection))
	args = append(args, c.InterpreterArgs...)
	args = append(args, "manage.py", "test")
	return append(args, c.Selection...)
}
