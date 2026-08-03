package engine

import (
	"fmt"

	"github.com/gianluca-v/django-test-tui/internal/discovery"
)

// DetectResult is the outcome of Detect (spec: engine-selection). Exactly
// one of two shapes holds: either Engine is the single unambiguous engine
// auto-detected for the project, or Coexistence is true and Engine is nil
// -- both a Django marker (manage.py) and a real pytest config signal (see
// HasRealPytestSignal) were found, so the caller (cmd/runner's composition
// root) must show the engine-picker UI instead of picking silently.
type DetectResult struct {
	Engine      Engine
	Coexistence bool
}

// Detect selects the Engine for the project rooted at dir, using
// filesystem markers alone -- no runner.yaml engine override handling here
// (see cmd/runner's resolveEngineSelection, which applies project.engine
// BEFORE ever calling Detect, per the override's "skips the prompt"
// contract). The managePy argument IS threaded in, though: it is
// runner.yaml's django.manage_py entrypoint override, so a project whose
// Django entrypoint is a non-conventional filename is still detected as
// Django (and, when a Django engine results, that override is carried into
// the returned Django engine so its FindRoot/Entrypoint honor it).
//
// Selection order (spec: engine-selection):
//  1. A Django entrypoint present (managePy override, else manage.py, else a
//     validated main.py -- see discovery.ResolveProject), no real pytest
//     config signal -> Django.
//  2. A real pytest config signal present, no Django entrypoint -> pytest.
//  3. BOTH present -> Coexistence: true, Engine: nil (caller shows the
//     picker).
//  4. Neither present -> error wrapping discovery.ErrProjectNotFound.
//
// A bare conftest.py alongside manage.py is deliberately NOT a pytest
// signal on its own (see HasRealPytestSignal's own doc comment) --
// pytest-django projects conventionally ship both files even when pytest
// is the sole runner, so treating conftest.py as ambiguous would interrupt
// every startup for that audience (scope decision, reconfirmed, obs #83).
func Detect(dir, managePy string) (DetectResult, error) {
	_, _, djErr := discovery.ResolveProject(dir, managePy)
	hasDjango := djErr == nil
	hasPytest := HasRealPytestSignal(dir)

	switch {
	case hasDjango && hasPytest:
		return DetectResult{Coexistence: true}, nil
	case hasDjango:
		return DetectResult{Engine: Django{ManagePy: managePy}}, nil
	case hasPytest:
		return DetectResult{Engine: Pytest{}}, nil
	default:
		return DetectResult{}, fmt.Errorf("engine: detect: %w", discovery.ErrProjectNotFound)
	}
}
