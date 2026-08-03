package engine

import (
	"github.com/gianluca-v/django-test-tui/internal/discovery"
	"github.com/gianluca-v/django-test-tui/internal/pyshim"
	"github.com/gianluca-v/django-test-tui/internal/runner"
)

// Django implements Engine for Django's manage.py test, wrapping the
// exact discovery/pyshim calls cmd/runner made directly before this seam
// -- this is the PR1 zero-behavior refactor (see design: "Non-regression
// strategy"). Every method delegates to the same pre-seam call, unchanged.
type Django struct {
	// ManagePy is the configured management-command entrypoint override
	// from runner.yaml (django.manage_py). Empty means auto-resolve
	// (manage.py, then a validated main.py; see discovery.ResolveProject).
	ManagePy string

	// TestBaseClasses are extra test-base-class names from runner.yaml
	// (discovery.test_base_classes), threaded into discovery.Scan so tests
	// inheriting from a custom base (e.g. BaseServiceTest) are discovered even
	// though static analysis cannot follow that base's own inheritance.
	// Nil/empty preserves the built-in "contains TestCase" behavior.
	TestBaseClasses []string

	// SourceRoots are directories the target adds to sys.path from
	// runner.yaml (discovery.source_roots, e.g. "BackEnd/apps"), threaded
	// into discovery.Scan so discovered module ids match the target's real
	// import paths rather than filesystem paths. Nil/empty keeps ids
	// project-root-relative.
	SourceRoots []string
}

// EntrypointResolver is implemented by engines whose test invocation targets
// a filesystem entrypoint script (Django's manage.py/main.py). cmd/runner
// injects the resolved filename into runner.Config.Entrypoint so the spawned
// argv invokes the right script. Engines without an entrypoint (e.g. pytest,
// invoked as `python -m pytest`) simply do not implement it.
type EntrypointResolver interface {
	Entrypoint(dir string) (string, error)
}

// Name returns "django".
func (Django) Name() string { return "django" }

// FindRoot resolves the Django project root under dir, honoring the
// configured manage.py override (see discovery.ResolveProject).
func (d Django) FindRoot(dir string) (string, error) {
	root, _, err := discovery.ResolveProject(dir, d.ManagePy)
	return root, err
}

// Entrypoint resolves the management-command filename for the project at
// dir (see discovery.ResolveProject), implementing EntrypointResolver so
// cmd/runner can thread it into runner.Config.Entrypoint.
func (d Django) Entrypoint(dir string) (string, error) {
	_, entrypoint, err := discovery.ResolveProject(dir, d.ManagePy)
	return entrypoint, err
}

// Discover delegates to discovery.Scan, threading the configured extra
// test-base-class names so a project whose tests inherit from a custom base
// is discovered (see TestBaseClasses).
func (d Django) Discover(interp discovery.Interpreter, root string) (discovery.Tree, error) {
	return discovery.Scan(interp, root, d.TestBaseClasses, d.SourceRoots)
}

// ExtractShim delegates to pyshim.Extract, unchanged.
func (Django) ExtractShim() (*pyshim.Extracted, error) {
	return pyshim.Extract()
}

// Invocation returns nil: runner.Config's built-in Django argv/env body
// (Args/FallbackArgs/Env's nil-Invocation default) already reproduces
// today's exact manage.py test invocation, so Django needs no Invocation
// strategy of its own -- see runner.Invocation's zero-behavior contract
// and the byte-identical regression guard in
// internal/runner/config_test.go.
func (Django) Invocation() runner.Invocation { return nil }
