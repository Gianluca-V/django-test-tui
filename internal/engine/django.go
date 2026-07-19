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
type Django struct{}

// Name returns "django".
func (Django) Name() string { return "django" }

// FindRoot delegates to discovery.FindProjectRoot, unchanged.
func (Django) FindRoot(dir string) (string, error) {
	return discovery.FindProjectRoot(dir)
}

// Discover delegates to discovery.Scan, unchanged.
func (Django) Discover(interp discovery.Interpreter, root string) (discovery.Tree, error) {
	return discovery.Scan(interp, root)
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
