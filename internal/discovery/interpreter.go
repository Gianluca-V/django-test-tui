package discovery

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Interpreter describes how to invoke a resolved Python interpreter: Path
// is the executable, Args are prefix args inserted before the target
// script/module path (e.g. ["-3"] for the final Windows-only `py -3`
// fallback tier -- see InterpreterResolver.Resolve).
type Interpreter struct {
	Path string
	Args []string
}

// ErrNoInterpreterFound is returned by InterpreterResolver.Resolve when
// every resolution tier is exhausted.
var ErrNoInterpreterFound = errors.New("no Python interpreter found (checked .venv, Poetry, Pipenv, system python3/python, and -- on Windows -- the py launcher)")

// InterpreterResolver resolves the Python interpreter for a Django
// project directory, following the design's first-match-wins order:
//
//	.venv -> Poetry -> Pipenv -> system python3, then python ->
//	(Windows only, final tier) `py -3`
//
// The `py` launcher is deliberately excluded from every venv-aware tier
// (it is not venv-aware and would silently escape an active
// virtualenv); it is reachable only as the last-resort tier, once every
// venv-aware path has already failed to find anything -- see design:
// "Interpreter & settings resolution".
type InterpreterResolver struct {
	// GOOS overrides runtime.GOOS (which venv layout to check, and
	// whether the final `py -3` tier applies at all). Defaults to
	// runtime.GOOS when empty.
	GOOS string

	// LookPath resolves a bare command name on PATH. Defaults to
	// exec.LookPath.
	LookPath func(name string) (string, error)

	// ResolvePoetryEnv is invoked only when projectDir/pyproject.toml
	// contains a "[tool.poetry]" section, returning the venv root
	// directory (as `poetry env info --path` would). Nil means Poetry
	// resolution is skipped entirely.
	ResolvePoetryEnv func(projectDir string) (string, error)

	// ResolvePipenvEnv is invoked only when projectDir/Pipfile exists,
	// returning the venv root directory (as `pipenv --venv` would). Nil
	// means Pipenv resolution is skipped entirely.
	ResolvePipenvEnv func(projectDir string) (string, error)
}

// Resolve returns the first interpreter found for projectDir, per the
// resolution order documented on InterpreterResolver.
func (r InterpreterResolver) Resolve(projectDir string) (Interpreter, error) {
	goos := r.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}

	if exe := venvExecutableAt(filepath.Join(projectDir, ".venv"), goos); fileExists(exe) {
		return Interpreter{Path: exe}, nil
	}

	if hasPoetryMarker(projectDir) && r.ResolvePoetryEnv != nil {
		if root, err := r.ResolvePoetryEnv(projectDir); err == nil && root != "" {
			if exe := venvExecutableAt(root, goos); fileExists(exe) {
				return Interpreter{Path: exe}, nil
			}
		}
	}

	if hasPipfileMarker(projectDir) && r.ResolvePipenvEnv != nil {
		if root, err := r.ResolvePipenvEnv(projectDir); err == nil && root != "" {
			if exe := venvExecutableAt(root, goos); fileExists(exe) {
				return Interpreter{Path: exe}, nil
			}
		}
	}

	lookPath := r.LookPath
	if lookPath == nil {
		lookPath = exec.LookPath
	}

	for _, name := range []string{"python3", "python"} {
		if path, err := lookPath(name); err == nil && path != "" {
			return Interpreter{Path: path}, nil
		}
	}

	if goos == "windows" {
		if path, err := lookPath("py"); err == nil && path != "" {
			return Interpreter{Path: path, Args: []string{"-3"}}, nil
		}
	}

	return Interpreter{}, fmt.Errorf("discovery: %s: %w", projectDir, ErrNoInterpreterFound)
}

// venvExecutableAt returns the interpreter executable path for a venv
// rooted at venvRoot, per the OS-specific layout.
func venvExecutableAt(venvRoot, goos string) string {
	if goos == "windows" {
		return filepath.Join(venvRoot, "Scripts", "python.exe")
	}
	return filepath.Join(venvRoot, "bin", "python")
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// hasPoetryMarker reports whether projectDir/pyproject.toml declares a
// "[tool.poetry]" section. A plain substring scan is deliberately used
// instead of a full TOML parse: this is a Phase-1 minimal resolver (no
// profile management), and the substring check is sufficient to detect
// the marker Poetry itself requires to be present verbatim.
func hasPoetryMarker(projectDir string) bool {
	data, err := os.ReadFile(filepath.Join(projectDir, "pyproject.toml"))
	if err != nil {
		return false
	}
	return strings.Contains(string(data), "[tool.poetry]")
}

func hasPipfileMarker(projectDir string) bool {
	return fileExists(filepath.Join(projectDir, "Pipfile"))
}
