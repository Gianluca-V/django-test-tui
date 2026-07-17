package main

import (
	"fmt"
	"os/exec"
	"strings"

	"github.com/gianluca-v/django-test-tui/internal/discovery"
)

// commandRunner runs an external command in dir with args, returning its
// stdout. It exists as a small injectable interface around the exec.Command
// system boundary (per the go-testing skill's rule on mocking system
// boundaries), so poetryEnvPath/pipenvEnvPath are unit-testable without a
// real `poetry`/`pipenv` binary on PATH.
type commandRunner func(name, dir string, args ...string) ([]byte, error)

// runCommand is the real commandRunner used outside tests.
func runCommand(name, dir string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	return cmd.Output()
}

// poetryEnvPath returns a discovery.InterpreterResolver.ResolvePoetryEnv
// implementation that runs `poetry env info --path` in projectDir via run
// -- the real command discovery.InterpreterResolver's doc comment
// documents as the Poetry resolution mechanism (see design: "Interpreter &
// settings resolution").
func poetryEnvPath(run commandRunner) func(projectDir string) (string, error) {
	return func(projectDir string) (string, error) {
		out, err := run("poetry", projectDir, "env", "info", "--path")
		if err != nil {
			return "", fmt.Errorf("poetry env info --path: %w", err)
		}
		return strings.TrimSpace(string(out)), nil
	}
}

// pipenvEnvPath returns a discovery.InterpreterResolver.ResolvePipenvEnv
// implementation that runs `pipenv --venv` in projectDir via run.
func pipenvEnvPath(run commandRunner) func(projectDir string) (string, error) {
	return func(projectDir string) (string, error) {
		out, err := run("pipenv", projectDir, "--venv")
		if err != nil {
			return "", fmt.Errorf("pipenv --venv: %w", err)
		}
		return strings.TrimSpace(string(out)), nil
	}
}

// newInterpreterResolver builds the real discovery.InterpreterResolver used
// by projectDiscoverer/projectRunner, wiring in real Poetry/Pipenv
// resolution instead of the zero-value discovery.InterpreterResolver{}
// (carried-forward gap from PR1d/1e: a real Poetry- or Pipenv-managed
// project without a plain .venv would silently fall through to system
// python).
func newInterpreterResolver() discovery.InterpreterResolver {
	return discovery.InterpreterResolver{
		ResolvePoetryEnv: poetryEnvPath(runCommand),
		ResolvePipenvEnv: pipenvEnvPath(runCommand),
	}
}
