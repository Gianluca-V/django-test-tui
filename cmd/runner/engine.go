package main

import (
	"errors"
	"fmt"

	"github.com/gianluca-v/django-test-tui/internal/engine"
)

// errEngineNotSelected is returned by engineHolder.get when the
// engine-picker screen's coexistence flow has not yet resolved a choice
// (spec: engine-selection, "Coexistence prompt") -- projectDiscoverer/
// projectRunner must never be called before that, since ui.Model's Init
// withholds discovery until the pick lands (see internal/ui's
// WithEngineChoices).
var errEngineNotSelected = errors.New("django-test-tui: no engine selected yet")

// engineHolder is the composition root's single mutable engine-selection
// slot, shared by pointer between projectDiscoverer, projectRunner, and
// the ui.EngineSelector adapter (SelectEngine below) -- a coexistence pick
// made from inside the running tea.Program must become visible to both
// without mutating a copy already embedded in an interface value (design:
// "UI depends on interfaces, not concretes"; ui.Model never sees
// engine.Engine directly, only the "django"/"pytest" name string threaded
// back through SelectEngine).
type engineHolder struct {
	eng engine.Engine
}

// get returns the currently selected engine, or errEngineNotSelected if no
// selection has been made yet (a coexistence pick is still pending).
func (h *engineHolder) get() (engine.Engine, error) {
	if h.eng == nil {
		return nil, errEngineNotSelected
	}
	return h.eng, nil
}

// SelectEngine implements ui.EngineSelector: it maps the user's confirmed
// engine-picker choice (a plain "django"/"pytest" string -- internal/ui
// never imports internal/engine) onto a concrete engine.Engine.
func (h *engineHolder) SelectEngine(name string) error {
	switch name {
	case "django":
		h.eng = engine.Django{}
	case "pytest":
		h.eng = engine.Pytest{}
	default:
		return fmt.Errorf("django-test-tui: unknown engine %q", name)
	}
	return nil
}

// resolveEngineSelection decides the initial engineHolder state and
// whether the engine-picker screen must be shown, from two inputs in
// priority order (spec: engine-selection):
//  1. projectEngine (runner.yaml's project.engine, already parsed and
//     validated by internal/config before this is called) -- an explicit
//     override always wins and skips both auto-detect and the picker.
//  2. engine.Detect(dir) -- filesystem-marker auto-detection. A genuine
//     manage.py+pytest-config coexistence leaves the holder unset (nil
//     Engine) and returns non-empty choices, which
//     ui.Model.WithEngineChoices uses to show the picker before Discovery
//     ever runs.
//
// A Detect failure (neither engine's markers present) is deliberately NOT
// surfaced as a startup error here -- it defaults the holder to
// engine.Django{}, preserving the exact pre-PR4 behavior of the TUI
// launching and the discovery screen showing its own actionable "no
// project found" error (see engine.Django.FindRoot) instead of a
// pre-launch exit or a stuck picker.
func resolveEngineSelection(dir, projectEngine string) (*engineHolder, []string) {
	holder := &engineHolder{}

	switch projectEngine {
	case "django":
		holder.eng = engine.Django{}
		return holder, nil
	case "pytest":
		holder.eng = engine.Pytest{}
		return holder, nil
	}

	result, err := engine.Detect(dir)
	switch {
	case err != nil:
		holder.eng = engine.Django{}
		return holder, nil
	case result.Coexistence:
		return holder, []string{"django", "pytest"}
	default:
		holder.eng = result.Engine
		return holder, nil
	}
}
