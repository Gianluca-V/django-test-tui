package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/gianluca-v/django-test-tui/internal/environment"
)

func writeEngineTestFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

// TestResolveEngineSelection_ManageOnly_NoChoicesDjango covers the
// non-regression requirement: a pure-Django project (no config override)
// auto-detects Django with zero engine choices, exactly as before PR4.
func TestResolveEngineSelection_ManageOnly_NoChoicesDjango(t *testing.T) {
	dir := t.TempDir()
	writeEngineTestFile(t, dir, "manage.py", "# manage.py\n")

	holder, choices := resolveEngineSelection(dir, "", "", nil, nil)

	if len(choices) != 0 {
		t.Fatalf("resolveEngineSelection() choices = %v, want none for a pure-Django project", choices)
	}
	eng, err := holder.get()
	if err != nil {
		t.Fatalf("holder.get() error = %v, want nil", err)
	}
	if eng.Name() != "django" {
		t.Fatalf("holder.get().Name() = %q, want %q", eng.Name(), "django")
	}
}

// TestResolveEngineSelection_PytestOnly_NoChoicesPytest triangulates with
// the other single-engine case.
func TestResolveEngineSelection_PytestOnly_NoChoicesPytest(t *testing.T) {
	dir := t.TempDir()
	writeEngineTestFile(t, dir, "pytest.ini", "[pytest]\n")

	holder, choices := resolveEngineSelection(dir, "", "", nil, nil)

	if len(choices) != 0 {
		t.Fatalf("resolveEngineSelection() choices = %v, want none for a pure-pytest project", choices)
	}
	eng, err := holder.get()
	if err != nil {
		t.Fatalf("holder.get() error = %v, want nil", err)
	}
	if eng.Name() != "pytest" {
		t.Fatalf("holder.get().Name() = %q, want %q", eng.Name(), "pytest")
	}
}

// TestResolveEngineSelection_Coexistence_ReturnsChoicesAndUnsetHolder
// covers the genuine coexistence case: the holder is left unset (get()
// errors) and the two engine choices are returned for ui.Model to show the
// picker with, before discovery ever runs.
func TestResolveEngineSelection_Coexistence_ReturnsChoicesAndUnsetHolder(t *testing.T) {
	dir := t.TempDir()
	writeEngineTestFile(t, dir, "manage.py", "# manage.py\n")
	writeEngineTestFile(t, dir, "pytest.ini", "[pytest]\n")

	holder, choices := resolveEngineSelection(dir, "", "", nil, nil)

	if len(choices) != 2 {
		t.Fatalf("resolveEngineSelection() choices = %v, want 2 (django, pytest)", choices)
	}
	if _, err := holder.get(); err == nil {
		t.Fatal("holder.get() error = nil, want an error before the coexistence pick lands")
	}
}

// TestResolveEngineSelection_ProjectEngineOverride_SkipsDetect covers the
// runner.yaml project.engine override: it must apply even when the
// filesystem would otherwise report a genuine coexistence, and must never
// return picker choices.
func TestResolveEngineSelection_ProjectEngineOverride_SkipsDetect(t *testing.T) {
	dir := t.TempDir()
	writeEngineTestFile(t, dir, "manage.py", "# manage.py\n")
	writeEngineTestFile(t, dir, "pytest.ini", "[pytest]\n")

	holder, choices := resolveEngineSelection(dir, "pytest", "", nil, nil)

	if len(choices) != 0 {
		t.Fatalf("resolveEngineSelection() choices = %v, want none when project.engine overrides", choices)
	}
	eng, err := holder.get()
	if err != nil {
		t.Fatalf("holder.get() error = %v, want nil", err)
	}
	if eng.Name() != "pytest" {
		t.Fatalf("holder.get().Name() = %q, want %q (override)", eng.Name(), "pytest")
	}
}

// TestResolveEngineSelection_ProjectEngineOverrideDjango_SkipsDetect
// triangulates the override with the other value.
func TestResolveEngineSelection_ProjectEngineOverrideDjango_SkipsDetect(t *testing.T) {
	dir := t.TempDir()
	writeEngineTestFile(t, dir, "pytest.ini", "[pytest]\n")

	holder, choices := resolveEngineSelection(dir, "django", "", nil, nil)

	if len(choices) != 0 {
		t.Fatalf("resolveEngineSelection() choices = %v, want none when project.engine overrides", choices)
	}
	eng, err := holder.get()
	if err != nil {
		t.Fatalf("holder.get() error = %v, want nil", err)
	}
	if eng.Name() != "django" {
		t.Fatalf("holder.get().Name() = %q, want %q (override)", eng.Name(), "django")
	}
}

// TestResolveEngineSelection_NoMarkers_DefaultsDjangoNoChoices covers a
// Detect failure (neither engine's markers present): the holder still
// defaults to Django (preserving the pre-PR4 behavior of the TUI launching
// and the discovery screen surfacing its own "no project found" error via
// Django's FindRoot), not a pre-launch exit or a stuck picker.
func TestResolveEngineSelection_NoMarkers_DefaultsDjangoNoChoices(t *testing.T) {
	dir := t.TempDir()

	holder, choices := resolveEngineSelection(dir, "", "", nil, nil)

	if len(choices) != 0 {
		t.Fatalf("resolveEngineSelection() choices = %v, want none when no markers are present", choices)
	}
	eng, err := holder.get()
	if err != nil {
		t.Fatalf("holder.get() error = %v, want nil (default Django)", err)
	}
	if eng.Name() != "django" {
		t.Fatalf("holder.get().Name() = %q, want %q (default fallback)", eng.Name(), "django")
	}
}

// TestEngineHolder_SelectEngine_ThenGetReturnsEngine covers
// engineHolder.SelectEngine (ui.EngineSelector's implementation) applying
// a coexistence pick.
func TestEngineHolder_SelectEngine_ThenGetReturnsEngine(t *testing.T) {
	h := &engineHolder{}

	if err := h.SelectEngine("pytest"); err != nil {
		t.Fatalf("SelectEngine() error = %v, want nil", err)
	}
	eng, err := h.get()
	if err != nil {
		t.Fatalf("get() error = %v, want nil", err)
	}
	if eng.Name() != "pytest" {
		t.Fatalf("get().Name() = %q, want %q", eng.Name(), "pytest")
	}
}

// TestEngineHolder_SelectEngine_UnknownName_ReturnsError covers the
// negative case: an unrecognized engine name must error, not silently pick
// one.
func TestEngineHolder_SelectEngine_UnknownName_ReturnsError(t *testing.T) {
	h := &engineHolder{}

	if err := h.SelectEngine("flask"); err == nil {
		t.Fatal("SelectEngine(\"flask\") error = nil, want an error for an unknown engine name")
	}
	if _, err := h.get(); err == nil {
		t.Fatal("get() error = nil after a failed SelectEngine, want the holder to stay unset")
	}
}

// TestProjectDiscoverer_Discover_PropagatesEngineNotSelectedError covers
// the composition root's holder indirection: while a coexistence pick is
// still pending (holder unset), Discover must surface that as an error
// instead of panicking on a nil engine.Engine.
func TestProjectDiscoverer_Discover_PropagatesEngineNotSelectedError(t *testing.T) {
	d := projectDiscoverer{dir: t.TempDir(), holder: &engineHolder{}}

	_, err := d.Discover()
	if err == nil {
		t.Fatal("Discover() error = nil, want errEngineNotSelected before a coexistence pick lands")
	}
}

// TestProjectRunner_Start_PropagatesEngineNotSelectedError triangulates
// the same guard on the run path.
func TestProjectRunner_Start_PropagatesEngineNotSelectedError(t *testing.T) {
	r := projectRunner{dir: t.TempDir(), holder: &engineHolder{}}

	_, err := r.Start(nil, environment.Profile{})
	if err == nil {
		t.Fatal("Start() error = nil, want errEngineNotSelected before a coexistence pick lands")
	}
}

// TestProjectRunner_StartFallback_PropagatesEngineNotSelectedError
// triangulates the guard on the fallback run path.
func TestProjectRunner_StartFallback_PropagatesEngineNotSelectedError(t *testing.T) {
	r := projectRunner{dir: t.TempDir(), holder: &engineHolder{}}

	_, err := r.StartFallback(nil, environment.Profile{})
	if err == nil {
		t.Fatal("StartFallback() error = nil, want errEngineNotSelected before a coexistence pick lands")
	}
}

// TestProjectDiscoverer_Discover_UsesSelectedEngine proves the holder
// indirection actually threads a resolved engine choice through to
// FindRoot -- once selected, Discover's error must come from the engine's
// OWN FindRoot (e.g. "no pytest project found"), not the
// errEngineNotSelected guard.
func TestProjectDiscoverer_Discover_UsesSelectedEngine(t *testing.T) {
	h := &engineHolder{}
	if err := h.SelectEngine("pytest"); err != nil {
		t.Fatalf("SelectEngine() error = %v", err)
	}
	d := projectDiscoverer{dir: t.TempDir(), holder: h} // empty dir: no pytest markers

	_, err := d.Discover()
	if err == nil {
		t.Fatal("Discover() error = nil, want the pytest engine's own FindRoot error for an empty dir")
	}
	if errors.Is(err, errEngineNotSelected) {
		t.Fatalf("Discover() error = %v, want the pytest FindRoot error, not errEngineNotSelected", err)
	}
}
