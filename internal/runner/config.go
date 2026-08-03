package runner

import (
	"io"
	"strings"

	"github.com/gianluca-v/django-test-tui/internal/pyshim"
	"github.com/gianluca-v/django-test-tui/internal/runner/textparse"
)

// Invocation is a pluggable argv/env-building strategy for
// Config.Args, Config.FallbackArgs, and Config.Env. It lets a non-Django
// test engine (e.g. pytest) supply its own invocation shape while reusing
// Config's InterpreterArgs/Selection/BaseEnv plumbing and runner.Spawn
// unchanged.
//
// A nil Invocation on Config means "use the built-in Django body" --
// Config's own methods then reproduce today's exact Django manage.py test
// argv/env, byte-for-byte, with no Invocation involved at all. This is the
// engine seam's zero-behavior contract (see design: "Argv generalization"):
// introducing Invocation is a pure refactor for every existing Django
// caller, guarded by
// TestConfig_Args_FallbackArgs_Env_NilInvocation_ByteIdenticalToDjangoBaseline
// in config_test.go.
type Invocation interface {
	// Args builds the live-run invocation argv for c (excluding the
	// interpreter executable itself).
	Args(c Config) []string

	// FallbackArgs builds the degraded fallback re-run invocation argv
	// for c (excluding the interpreter executable itself).
	FallbackArgs(c Config) []string

	// Env builds the full child process environment for c.
	Env(c Config) []string

	// ParseFallback parses r -- the fallback re-run's captured
	// stdout+stderr (see SpawnFallback) -- into a Summary shaped
	// identically regardless of engine, so the fallback UI
	// (internal/ui/fallback) consumes either engine's degraded re-run
	// unchanged (see spec: "Capability: pytest-textparse").
	ParseFallback(r io.Reader) (textparse.Summary, error)
}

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
	// environment.DefaultResolver.Detect). Spawn passes the
	// interpreter executable itself separately; Args() prepends these so
	// the full invocation becomes e.g. `py -3 manage.py test ...` instead
	// of a bare `py manage.py test ...` that silently drops the "-3".
	InterpreterArgs []string

	// BaseEnv is the environment to inherit before patching in
	// PYTHONPATH (e.g. os.Environ()). DJANGO_SETTINGS_MODULE, if present,
	// passes through unchanged -- Config never touches it.
	BaseEnv []string

	// Invocation is the argv/env-building strategy Args/FallbackArgs/Env
	// delegate to. Nil means "use the built-in Django body" -- see
	// Invocation's doc comment for the zero-behavior contract this
	// depends on.
	Invocation Invocation

	// Entrypoint is the Django management-command filename to invoke (the
	// script argument before "test", e.g. "manage.py" or a hand-rolled
	// "main.py" that calls execute_from_command_line). Empty defaults to
	// "manage.py", preserving the exact pre-existing argv for every caller
	// that does not set it. Only the built-in Django body reads this; a
	// non-nil Invocation (e.g. pytest) builds its own argv and ignores it.
	Entrypoint string

	// ExtraArgs are extra flags appended to the built-in Django `manage.py
	// test` invocation (and fallback re-run) -- e.g. ["--keepdb"] (from
	// runner.yaml's django.test_args). Placed after the runner's own flags
	// and before the selection. Empty adds nothing; a non-nil Invocation
	// (pytest) ignores it.
	ExtraArgs []string

	// Coverage, when non-nil, wraps the built-in Django invocation in `python
	// -m coverage run` so a post-run `coverage json` can report line coverage
	// (see CoverageConfig). Nil means no coverage (zero overhead, byte-identical
	// argv). Only the built-in Django body honors it; a non-nil Invocation
	// (pytest) ignores it, and the fallback re-run never wraps (coverage there
	// would only complicate the text parse).
	Coverage *CoverageConfig
}

// CoverageConfig parameterizes the `coverage run` wrapper prepended to the
// Django invocation when Config.Coverage is set.
type CoverageConfig struct {
	// DataFile is the --data-file path coverage writes to -- a temp file kept
	// out of the user's project so a run never litters a stray .coverage there.
	DataFile string

	// ParallelMode adds `--parallel-mode` so coverage measures Django's
	// `--parallel` worker subprocesses too (each writes a data-file suffix the
	// post-run `coverage combine` merges). Set when the run is itself parallel.
	ParallelMode bool
}

// entrypointOrDefault returns c.Entrypoint, defaulting to "manage.py" when
// unset so the built-in Django argv is byte-identical to its historical
// form for every caller that never sets Entrypoint.
func (c Config) entrypointOrDefault() string {
	if c.Entrypoint == "" {
		return "manage.py"
	}
	return c.Entrypoint
}

// Args assembles the full test-run invocation argv (excluding the
// interpreter executable itself). With a nil Invocation (the Django
// default):
//
//	[<InterpreterArgs...>, "manage.py", "test", "--testrunner=<pkg>.NDJSONRunner", "-v0", <selection...>]
//
// With a non-nil Invocation, Args delegates to it instead.
func (c Config) Args() []string {
	if c.Invocation != nil {
		return c.Invocation.Args(c)
	}
	return djangoArgs(c)
}

// Env builds the full child process environment. With a nil Invocation
// (the Django default): BaseEnv with PYTHONPATH patched to prepend the
// extracted shim's directory, preserving every other existing entry
// (including any existing PYTHONPATH value, via pyshim.BuildPYTHONPATH)
// unchanged. Every other variable -- notably DJANGO_SETTINGS_MODULE --
// passes through untouched.
//
// A nil Extracted (the fallback re-run's Config never injects the NDJSON
// shim, see FallbackArgs) means there is no shim directory to prepend --
// Env() returns BaseEnv unchanged rather than dereferencing a nil pointer.
//
// With a non-nil Invocation, Env delegates to it instead.
func (c Config) Env() []string {
	if c.Invocation != nil {
		return c.Invocation.Env(c)
	}
	return djangoEnv(c)
}

// FallbackArgs assembles the invocation argv for a degraded fallback
// re-run (see design: "Fallback triggers" -> "invoking
// internal/runner/textparse"). With a nil Invocation (the Django default):
// the same selection, but WITHOUT the NDJSON --testrunner flag -- Django's
// default TextTestRunner then produces plain text output for
// internal/runner/textparse.Parse to consume post-hoc. -v0 is deliberately
// not passed either, since the default verbosity (1) is what carries the
// FAIL:/ERROR: sections and per-test dots textparse relies on.
//
// With a non-nil Invocation, FallbackArgs delegates to it instead.
func (c Config) FallbackArgs() []string {
	if c.Invocation != nil {
		return c.Invocation.FallbackArgs(c)
	}
	return djangoFallbackArgs(c)
}

// ParseFallback parses r into a Summary. With a nil Invocation (the Django
// default): delegates to textparse.Parse (Django's TextTestRunner text
// format) -- byte-identical to what SpawnFallback called directly before
// this seam existed. With a non-nil Invocation, ParseFallback delegates to
// it instead.
func (c Config) ParseFallback(r io.Reader) (textparse.Summary, error) {
	if c.Invocation != nil {
		return c.Invocation.ParseFallback(r)
	}
	return textparse.Parse(r)
}

// djangoArgs is the built-in Django body for Config.Args -- see Args's doc
// comment. Kept as a free function (rather than inlined) so it can be
// reused verbatim as the nil-Invocation default without duplicating the
// argv-assembly logic.
func djangoArgs(c Config) []string {
	args := make([]string, 0, len(c.InterpreterArgs)+9+len(c.Selection))
	args = append(args, c.InterpreterArgs...)
	// When coverage is requested, wrap the whole `manage.py test ...` command
	// in `python -m coverage run --data-file=<f> [--parallel-mode]` so line
	// coverage is measured across the entire process (and, with --parallel-mode,
	// across Django's worker subprocesses). The dup'd NDJSON protocol channel
	// (os.dup(1) in the shim) is unaffected -- verified against real Django.
	if c.Coverage != nil {
		args = append(args, "-m", "coverage", "run", "--data-file="+c.Coverage.DataFile)
		if c.Coverage.ParallelMode {
			args = append(args, "--parallel-mode")
		}
	}
	args = append(args,
		c.entrypointOrDefault(),
		"test",
		"--testrunner="+pyshim.TestRunnerArg(c.Extracted.PackageName),
		"-v0",
		// The runner spawns Django with no interactive TTY, so it must never
		// block on (or fail against) Django's "the test database already
		// exists -- destroy it?" prompt. --noinput auto-destroys and recreates
		// a leftover test DB (e.g. one orphaned by a previously cancelled or
		// crashed run), which would otherwise raise ProgrammingError:
		// "database ... already exists" and break every subsequent run.
		"--noinput",
	)
	args = append(args, c.ExtraArgs...)
	return append(args, c.Selection...)
}

// djangoEnv is the built-in Django body for Config.Env -- see Env's doc
// comment.
func djangoEnv(c Config) []string {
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

// djangoFallbackArgs is the built-in Django body for Config.FallbackArgs --
// see FallbackArgs's doc comment.
func djangoFallbackArgs(c Config) []string {
	args := make([]string, 0, len(c.InterpreterArgs)+3+len(c.Selection))
	args = append(args, c.InterpreterArgs...)
	// --noinput for the same non-interactive reason as djangoArgs: the
	// degraded fallback re-run must also never block on / fail against the
	// "test database already exists" prompt.
	args = append(args, c.entrypointOrDefault(), "test", "--noinput")
	args = append(args, c.ExtraArgs...)
	return append(args, c.Selection...)
}
