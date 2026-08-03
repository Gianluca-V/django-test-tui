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

	// managePy is runner.yaml's django.manage_py entrypoint override,
	// captured at construction so a coexistence pick that resolves to Django
	// (SelectEngine below) carries it too -- not just the resolveEngineSelection
	// auto-detect path.
	managePy string

	// testBaseClasses is runner.yaml's discovery.test_base_classes, captured
	// alongside managePy for the same reason: a coexistence pick that
	// resolves to Django must carry the extra test-base-class names too.
	testBaseClasses []string

	// sourceRoots is runner.yaml's discovery.source_roots, captured for the
	// same reason -- a coexistence pick that resolves to Django must carry
	// the sys.path source roots that make discovered ids importable.
	sourceRoots []string
}

// setDiscovery updates the discovery-affecting config (source roots + extra
// test base-class names) on the held Django engine and the holder's own
// copies, so a subsequent discovery run uses them -- the apply half of the
// in-app Settings panel (see settingsPersister.ApplyDiscovery). A held pytest
// engine has no such concept, so only the holder's copies are updated then.
func (h *engineHolder) setDiscovery(sourceRoots, testBaseClasses []string) {
	h.sourceRoots = sourceRoots
	h.testBaseClasses = testBaseClasses
	if dj, ok := h.eng.(engine.Django); ok {
		dj.SourceRoots = sourceRoots
		dj.TestBaseClasses = testBaseClasses
		h.eng = dj
	}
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
		h.eng = engine.Django{ManagePy: h.managePy, TestBaseClasses: h.testBaseClasses, SourceRoots: h.sourceRoots}
	case "pytest":
		h.eng = engine.Pytest{}
	default:
		return fmt.Errorf("django-test-tui: unknown engine %q", name)
	}
	return nil
}

// resolveEntrypoint returns the management-command filename to thread into
// runner.Config.Entrypoint for eng, or "" for engines that have no
// filesystem entrypoint (e.g. pytest, invoked as `python -m pytest`). Only
// engines implementing engine.EntrypointResolver (currently Django) resolve
// a name; every other engine leaves Config.Entrypoint empty, which
// runner.Config treats as the historical "manage.py" default and, for a
// non-nil Invocation like pytest's, ignores entirely.
func resolveEntrypoint(eng engine.Engine, dir string) (string, error) {
	if er, ok := eng.(engine.EntrypointResolver); ok {
		return er.Entrypoint(dir)
	}
	return "", nil
}

// resolveEngineSelection decides the initial engineHolder state and
// whether the engine-picker screen must be shown, from two inputs in
// priority order (spec: engine-selection):
//  1. projectEngine (runner.yaml's project.engine, already parsed and
//     validated by internal/config before this is called) -- an explicit
//     override always wins and skips both auto-detect and the picker.
//  2. engine.Detect(dir, managePy) -- filesystem-marker auto-detection
//     (managePy is runner.yaml's django.manage_py entrypoint override,
//     threaded so a non-conventional Django entrypoint still detects). A
//     genuine Django+pytest-config coexistence leaves the holder unset (nil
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
func resolveEngineSelection(dir, projectEngine, managePy string, testBaseClasses, sourceRoots []string) (*engineHolder, []string) {
	holder := &engineHolder{managePy: managePy, testBaseClasses: testBaseClasses, sourceRoots: sourceRoots}
	djangoEngine := engine.Django{ManagePy: managePy, TestBaseClasses: testBaseClasses, SourceRoots: sourceRoots}

	switch projectEngine {
	case "django":
		holder.eng = djangoEngine
		return holder, nil
	case "pytest":
		holder.eng = engine.Pytest{}
		return holder, nil
	}

	result, err := engine.Detect(dir, managePy)
	switch {
	case err != nil:
		holder.eng = djangoEngine
		return holder, nil
	case result.Coexistence:
		return holder, []string{"django", "pytest"}
	default:
		// Detect stamps the returned Django with managePy (which drives
		// detection) but not the discovery-only test_base_classes -- stamp
		// that here so an auto-detected Django engine still carries it.
		if dj, ok := result.Engine.(engine.Django); ok {
			dj.TestBaseClasses = testBaseClasses
			dj.SourceRoots = sourceRoots
			holder.eng = dj
		} else {
			holder.eng = result.Engine
		}
		return holder, nil
	}
}
