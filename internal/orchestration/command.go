package orchestration

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"time"
)

// CommandProvider runs a shell command for Setup and (optionally) another
// for Teardown, via the OS-appropriate shell (see design: "Cross-platform
// provider exec"). It is simpler than internal/runner's Spawn: no NDJSON
// decoding, no Job-Object tree-kill -- context cancellation/timeout kills
// only the direct child (accepted risk for short migrate/seed-style
// commands, documented in the design).
type CommandProvider struct {
	// NameStr is returned verbatim by Name().
	NameStr string
	// SetupCmd is the shell command line run by Setup. Empty is a no-op.
	SetupCmd string
	// TeardownCmd is the shell command line run by Teardown. Empty is a
	// no-op -- a provider that only needs Setup does not have to set this.
	TeardownCmd string
	// Dir is the working directory for both commands. Empty uses the
	// current process's working directory (exec.Cmd default).
	Dir string
	// Env is appended to os.Environ() as overrides ("KEY=VALUE" entries).
	Env []string
	// Timeout bounds each command's run time. Zero means no timeout.
	Timeout time.Duration
}

// Name returns NameStr.
func (p *CommandProvider) Name() string { return p.NameStr }

// Setup runs SetupCmd. An empty SetupCmd is a no-op returning nil.
func (p *CommandProvider) Setup(ctx context.Context) error {
	return runShellCommand(ctx, p.SetupCmd, p.Dir, p.Env, p.Timeout)
}

// Teardown runs TeardownCmd. An empty TeardownCmd is a no-op returning nil.
func (p *CommandProvider) Teardown(ctx context.Context) error {
	return runShellCommand(ctx, p.TeardownCmd, p.Dir, p.Env, p.Timeout)
}

// ScriptKind selects the interpreter used to invoke a script file. The zero
// value (ScriptKindAuto) invokes the file through the OS-appropriate shell,
// the same way CommandProvider invokes a command string.
type ScriptKind string

const (
	ScriptKindAuto       ScriptKind = ""
	ScriptKindBash       ScriptKind = "bash"
	ScriptKindPowerShell ScriptKind = "powershell"
	ScriptKindPython     ScriptKind = "python"
	ScriptKindExec       ScriptKind = "exec"
)

// ScriptProvider runs a script file for Setup and (optionally) another file
// for Teardown, via the interpreter selected by Kind (see design:
// "Cross-platform provider exec").
type ScriptProvider struct {
	// NameStr is returned verbatim by Name().
	NameStr string
	// SetupScript is the path to the script run by Setup. Empty is a no-op.
	SetupScript string
	// TeardownScript is the path to the script run by Teardown. Empty is a
	// no-op.
	TeardownScript string
	// Kind selects the interpreter. Zero value auto-selects the OS shell.
	Kind ScriptKind
	// Dir is the working directory for both scripts.
	Dir string
	// Env is appended to os.Environ() as overrides ("KEY=VALUE" entries).
	Env []string
	// Timeout bounds each script's run time. Zero means no timeout.
	Timeout time.Duration
}

// Name returns NameStr.
func (p *ScriptProvider) Name() string { return p.NameStr }

// Setup runs SetupScript. An empty SetupScript is a no-op returning nil.
func (p *ScriptProvider) Setup(ctx context.Context) error {
	return runScript(ctx, p.SetupScript, p.Kind, p.Dir, p.Env, p.Timeout)
}

// Teardown runs TeardownScript. An empty TeardownScript is a no-op
// returning nil.
func (p *ScriptProvider) Teardown(ctx context.Context) error {
	return runScript(ctx, p.TeardownScript, p.Kind, p.Dir, p.Env, p.Timeout)
}

// shellInvocationFor returns the shell binary and arguments used to run
// command on the given goos: "cmd /C <command>" on Windows, "sh -c
// <command>" everywhere else. It takes goos as a parameter (rather than
// reading runtime.GOOS directly) so both branches are unit-testable from a
// single host (see command_test.go: TestShellInvocation).
func shellInvocationFor(goos, command string) (string, []string) {
	if goos == "windows" {
		return "cmd", []string{"/C", command}
	}
	return "sh", []string{"-c", command}
}

// scriptInvocationFor returns the interpreter binary and arguments used to
// run the script at path for the given kind and goos.
func scriptInvocationFor(goos, path string, kind ScriptKind) (string, []string) {
	switch kind {
	case ScriptKindBash:
		return "bash", []string{path}
	case ScriptKindPowerShell:
		return "powershell", []string{"-NoProfile", "-File", path}
	case ScriptKindPython:
		return "python", []string{path}
	case ScriptKindExec:
		return path, nil
	default:
		if goos == "windows" {
			return "cmd", []string{"/C", path}
		}
		return "sh", []string{path}
	}
}

// buildEnv returns os.Environ() with overrides appended (overrides win on
// duplicate keys, matching os/exec's own last-wins env lookup behavior).
func buildEnv(overrides []string) []string {
	if len(overrides) == 0 {
		return os.Environ()
	}
	return append(os.Environ(), overrides...)
}

// runShellCommand runs command (empty is a no-op) via the current OS's
// shell, with dir/env/timeout applied. A non-zero exit or a timeout both
// return a non-nil error (spec: "Non-zero exit is a failure", "Timeout
// kills process").
func runShellCommand(ctx context.Context, command, dir string, env []string, timeout time.Duration) error {
	if command == "" {
		return nil
	}
	name, args := shellInvocationFor(runtime.GOOS, command)
	return runOne(ctx, name, args, dir, env, timeout)
}

// runScript runs the script at path (empty is a no-op) via the interpreter
// selected by kind, with dir/env/timeout applied.
func runScript(ctx context.Context, path string, kind ScriptKind, dir string, env []string, timeout time.Duration) error {
	if path == "" {
		return nil
	}
	name, args := scriptInvocationFor(runtime.GOOS, path, kind)
	return runOne(ctx, name, args, dir, env, timeout)
}

// runOne executes name/args as a child process with dir/env/timeout
// applied. context.WithTimeout + exec.CommandContext kills the direct child
// on timeout (see design: "Cross-platform provider exec" -- grandchildren
// may orphan, accepted risk for this slice).
//
// Output is deliberately NOT captured (Stdout/Stderr left nil, which Go
// connects directly to the OS null device instead of an anonymous pipe --
// see os/exec docs). Capturing output would require an anonymous pipe and a
// copying goroutine that cmd.Wait() blocks on until every inherited copy of
// the pipe's write end closes; on Windows, a shell-spawned grandchild (e.g.
// "cmd /C" launching a child process) can inherit a handle to that pipe
// even when its own output is redirected elsewhere, so a killed direct
// child would still leave Wait() -- and therefore this timeout path --
// blocked until the grandchild itself exits (this is the exact hazard
// internal/runner's JD-1 fix solves for the test-run process; out of scope
// for this simpler provider exec). Skipping output capture entirely avoids
// the pipe altogether, so a killed direct child always unblocks promptly.
func runOne(ctx context.Context, name string, args []string, dir string, env []string, timeout time.Duration) error {
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = buildEnv(env)

	err := cmd.Run()
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("orchestration: command timed out after %s: %s %v", timeout, name, args)
		}
		return fmt.Errorf("orchestration: command failed: %s %v: %w", name, args, err)
	}
	return nil
}
