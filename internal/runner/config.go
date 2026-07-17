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

	// BaseEnv is the environment to inherit before patching in
	// PYTHONPATH (e.g. os.Environ()). DJANGO_SETTINGS_MODULE, if present,
	// passes through unchanged -- Config never touches it.
	BaseEnv []string
}

// Args assembles the manage.py test invocation argv (excluding the
// interpreter executable itself):
//
//	["manage.py", "test", "--testrunner=<pkg>.NDJSONRunner", "-v0", <selection...>]
func (c Config) Args() []string {
	args := []string{
		"manage.py",
		"test",
		"--testrunner=" + pyshim.TestRunnerArg(c.Extracted.PackageName),
		"-v0",
	}
	return append(args, c.Selection...)
}

// Env builds the full child process environment: BaseEnv with PYTHONPATH
// patched to prepend the extracted shim's directory, preserving every
// other existing entry (including any existing PYTHONPATH value, via
// pyshim.BuildPYTHONPATH) unchanged. Every other variable -- notably
// DJANGO_SETTINGS_MODULE -- passes through untouched.
func (c Config) Env() []string {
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
