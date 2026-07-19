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
// filesystem markers alone -- no runner.yaml override handling here (see
// cmd/runner's resolveEngineSelection, which applies project.engine BEFORE
// ever calling Detect, per the override's "skips the prompt" contract).
//
// Selection order (spec: engine-selection):
//  1. manage.py present, no real pytest config signal -> Django.
//  2. A real pytest config signal present, no manage.py -> pytest.
//  3. BOTH present -> Coexistence: true, Engine: nil (caller shows the
//     picker).
//  4. Neither present -> error wrapping discovery.ErrProjectNotFound.
//
// A bare conftest.py alongside manage.py is deliberately NOT a pytest
// signal on its own (see HasRealPytestSignal's own doc comment) --
// pytest-django projects conventionally ship both files even when pytest
// is the sole runner, so treating conftest.py as ambiguous would interrupt
// every startup for that audience (scope decision, reconfirmed, obs #83).
func Detect(dir string) (DetectResult, error) {
	_, djErr := discovery.FindProjectRoot(dir)
	hasDjango := djErr == nil
	hasPytest := HasRealPytestSignal(dir)

	switch {
	case hasDjango && hasPytest:
		return DetectResult{Coexistence: true}, nil
	case hasDjango:
		return DetectResult{Engine: Django{}}, nil
	case hasPytest:
		return DetectResult{Engine: Pytest{}}, nil
	default:
		return DetectResult{}, fmt.Errorf("engine: detect: %w", discovery.ErrProjectNotFound)
	}
}
