package environment

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/gianluca-v/django-test-tui/internal/config"
)

// Interpreter describes one detected Python interpreter invocation: Path
// is the executable, Args are prefix args inserted before the
// script/module path (e.g. ["-3"] for the Windows-only final `py -3`
// tier), and Source is a short human-readable label identifying which
// resolution tier found it (e.g. "venv", "poetry", "pipenv",
// "system (python3)", "py launcher (-3)") -- used to render the
// environment picker screen (see internal/ui/picker).
type Interpreter struct {
	Path   string
	Args   []string
	Source string
}

// ErrNoInterpreterFound is returned by Resolver.Detect when every
// resolution tier is exhausted.
var ErrNoInterpreterFound = errors.New("no Python interpreter found (checked .venv, Poetry, Pipenv, system python3/python, and -- on Windows -- the py launcher)")

// Resolver detects the Python interpreters and DJANGO_SETTINGS_MODULE
// candidates available for a Django project. internal/ui depends only on
// this interface (design: "UI depends on interfaces, not concretes");
// cmd/runner wires DefaultResolver's concrete implementation into it, and
// separately reuses it to pick the interpreter that actually runs a test
// (feeding discovery.Scan/runner.Spawn), the same pattern used for
// discovery wiring.
type Resolver interface {
	// Detect returns every interpreter this resolver can find, in
	// resolution-tier order (first entry = the resolution order's
	// highest-priority match, used as the default when no explicit
	// environment profile has been picked). Returns an
	// ErrNoInterpreterFound-wrapping error only when nothing was found
	// at all.
	Detect() ([]Interpreter, error)

	// SettingsModules returns candidate DJANGO_SETTINGS_MODULE values --
	// currently just the configured runner.yaml override, if any (see
	// internal/config). An empty (nil) slice, with a nil error, means no
	// candidate could be detected; the picker screen still lets the user
	// enter a value manually in that case (spec: environment-manager,
	// "let the user select DJANGO_SETTINGS_MODULE/profile").
	SettingsModules() ([]string, error)
}

// DefaultResolver is the concrete, production Resolver implementation --
// relocated from the retired discovery.InterpreterResolver (Phase 1),
// which stopped at the first successfully resolved tier; DefaultResolver
// enumerates every tier instead (see package doc).
type DefaultResolver struct {
	// ProjectDir is the Django project root to resolve against (the
	// caller is responsible for having already run
	// discovery.FindProjectRoot).
	ProjectDir string

	// GOOS overrides runtime.GOOS (which venv layout to check, and
	// whether the final `py -3` tier applies at all). Defaults to
	// runtime.GOOS when empty.
	GOOS string

	// LookPath resolves a bare command name on PATH. Defaults to
	// exec.LookPath.
	LookPath func(name string) (string, error)

	// ResolvePoetryEnv is invoked only when ProjectDir/pyproject.toml
	// contains a "[tool.poetry]" section, returning the venv root
	// directory (as `poetry env info --path` would). Nil means Poetry
	// resolution is skipped entirely.
	ResolvePoetryEnv func(projectDir string) (string, error)

	// ResolvePipenvEnv is invoked only when ProjectDir/Pipfile exists,
	// returning the venv root directory (as `pipenv --venv` would). Nil
	// means Pipenv resolution is skipped entirely.
	ResolvePipenvEnv func(projectDir string) (string, error)
}

// Detect returns every interpreter found for ProjectDir. See the Resolver
// interface doc for ordering/default semantics.
func (r DefaultResolver) Detect() ([]Interpreter, error) {
	goos := r.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}

	var found []Interpreter

	if exe := venvExecutableAt(filepath.Join(r.ProjectDir, ".venv"), goos); fileExists(exe) {
		found = append(found, Interpreter{Path: exe, Source: "venv"})
	}

	if hasPoetryMarker(r.ProjectDir) && r.ResolvePoetryEnv != nil {
		if root, err := r.ResolvePoetryEnv(r.ProjectDir); err == nil && root != "" {
			if exe := venvExecutableAt(root, goos); fileExists(exe) {
				found = append(found, Interpreter{Path: exe, Source: "poetry"})
			}
		}
	}

	if hasPipfileMarker(r.ProjectDir) && r.ResolvePipenvEnv != nil {
		if root, err := r.ResolvePipenvEnv(r.ProjectDir); err == nil && root != "" {
			if exe := venvExecutableAt(root, goos); fileExists(exe) {
				found = append(found, Interpreter{Path: exe, Source: "pipenv"})
			}
		}
	}

	lookPath := r.LookPath
	if lookPath == nil {
		lookPath = exec.LookPath
	}

	for _, name := range []string{"python3", "python"} {
		if path, err := lookPath(name); err == nil && path != "" {
			found = append(found, Interpreter{Path: path, Source: "system (" + name + ")"})
		}
	}

	if goos == "windows" {
		if path, err := lookPath("py"); err == nil && path != "" {
			found = append(found, Interpreter{Path: path, Args: []string{"-3"}, Source: "py launcher (-3)"})
		}
	}

	if len(found) == 0 {
		return nil, fmt.Errorf("environment: %s: %w", r.ProjectDir, ErrNoInterpreterFound)
	}
	return found, nil
}

// SettingsModules returns the runner.yaml django.settings_module override
// for ProjectDir, if any -- see the Resolver interface doc.
func (r DefaultResolver) SettingsModules() ([]string, error) {
	cfg, err := config.LoadProjectConfig(filepath.Join(r.ProjectDir, "runner.yaml"))
	if err != nil {
		return nil, err
	}
	if cfg.Django.SettingsModule == "" {
		return nil, nil
	}
	return []string{cfg.Django.SettingsModule}, nil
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
// instead of a full TOML parse -- this is a thin resolver, and the
// substring check is sufficient to detect the marker Poetry itself
// requires to be present verbatim.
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
