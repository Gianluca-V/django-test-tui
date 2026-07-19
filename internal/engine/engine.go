// Package engine abstracts the underlying test framework (Django's
// manage.py test, pytest, ...) behind one Engine interface, so the
// composition root (cmd/runner) selects ONE engine at startup instead of
// hardcoding discovery/pyshim/argv calls throughout. internal/runner
// (spawn/cancel/Job-Object/pipes) and internal/ui stay engine-agnostic
// behind their existing interfaces -- engine sits above runner/discovery/
// pyshim, below cmd, and internal/ui never imports it (see design:
// "Technical Approach").
package engine

import (
	"github.com/gianluca-v/django-test-tui/internal/discovery"
	"github.com/gianluca-v/django-test-tui/internal/pyshim"
	"github.com/gianluca-v/django-test-tui/internal/runner"
)

// Engine abstracts one underlying test framework behind the operations
// cmd/runner's composition root needs to discover and run tests without
// hardcoding a specific framework's calls.
type Engine interface {
	// Name identifies the engine, e.g. "django" or "pytest".
	Name() string

	// FindRoot locates the project root starting from dir.
	FindRoot(dir string) (string, error)

	// Discover scans root for the test tree using the given interpreter.
	Discover(interp discovery.Interpreter, root string) (discovery.Tree, error)

	// ExtractShim extracts the NDJSON shim used for a live (non-fallback)
	// run.
	ExtractShim() (*pyshim.Extracted, error)

	// Invocation returns the runner.Invocation strategy this engine uses
	// to build argv/env for Config.Args/FallbackArgs/Env. A nil return
	// means "use runner.Config's built-in Django body" -- see
	// runner.Invocation's nil contract.
	Invocation() runner.Invocation
}
