package ui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/ui/settings"
)

// fakeSettingsStore records ApplyDiscovery/Persist calls so the root-model
// Settings flow can be asserted without touching the filesystem or the real
// engine.
type fakeSettingsStore struct {
	initial   settings.Values
	applied   [][]string // ApplyDiscovery testBaseClasses arg, per call
	persisted []settings.Values
}

func (f *fakeSettingsStore) Load() settings.Values { return f.initial }

func (f *fakeSettingsStore) ApplyDiscovery(sourceRoots, testBaseClasses []string) {
	f.applied = append(f.applied, append([]string(nil), testBaseClasses...))
}

func (f *fakeSettingsStore) Persist(v settings.Values) error {
	f.persisted = append(f.persisted, v)
	return nil
}

func sendRunes(m Model, s string) Model {
	for _, r := range s {
		updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		m = updated.(Model)
	}
	return m
}

// enterSourceRootsList navigates to the Source roots list field and opens its
// sub-editor (the fSourceRoots index is 3: engine, settings, manage_py,
// source_roots).
func enterSourceRootsList(m Model) Model {
	for i := 0; i < 3; i++ {
		updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyDown})
		m = updated.(Model)
	}
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter}) // open list editor
	return updated.(Model)
}

// TestSettings_EditApplies_PersistsAndRediscovers is the root-level contract:
// adding a source root applies it to the composition root (so discovery uses
// it), schedules an overlay persist, and re-runs discovery -- all from live
// keystrokes, no restart.
func TestSettings_EditApplies_PersistsAndRediscovers(t *testing.T) {
	store := &fakeSettingsStore{}
	m := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{}).WithSettings(store)

	updated, _ := m.Update(treeDiscoveredMsg{tree: smallDiscoveredTree()})
	m = updated.(Model)
	m.screen = ScreenSettings

	m = enterSourceRootsList(m)
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}}) // add mode
	m = updated.(Model)
	if !m.settingsScreen.Editing() {
		t.Fatal("after 'a', settings panel not in editing mode")
	}
	m = sendRunes(m, "BackEnd/apps")
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	drainCmd(t, cmd) // execute the persist (+ re-discover) batch

	// A discovery field changed -> ApplyDiscovery called, discovery re-run.
	if len(store.applied) != 1 {
		t.Fatalf("store.applied = %v, want one ApplyDiscovery call", store.applied)
	}
	if len(store.persisted) != 1 || len(store.persisted[0].SourceRoots) != 1 || store.persisted[0].SourceRoots[0] != "BackEnd/apps" {
		t.Fatalf("store.persisted = %+v, want one persist carrying SourceRoots [BackEnd/apps]", store.persisted)
	}
	if m.discoveryState != discoveryLoading {
		t.Errorf("discoveryState = %v, want discoveryLoading (re-discovery)", m.discoveryState)
	}
	if cmd == nil {
		t.Error("expected a non-nil command batch (persist + re-discover), got nil")
	}
}

// TestSettings_NonDiscoveryEdit_PersistsWithoutRediscovery proves editing a
// non-discovery field (the engine enum) persists to the overlay but does NOT
// re-run discovery (it takes effect on next launch).
func TestSettings_NonDiscoveryEdit_PersistsWithoutRediscovery(t *testing.T) {
	store := &fakeSettingsStore{}
	m := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{}).WithSettings(store)
	updated, _ := m.Update(treeDiscoveredMsg{tree: smallDiscoveredTree()})
	m = updated.(Model)
	m.screen = ScreenSettings

	// cursor starts on the Engine enum; space cycles it -> a change.
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeySpace})
	m = updated.(Model)
	drainCmd(t, cmd) // execute the persist

	if len(store.persisted) != 1 || store.persisted[0].Engine != "django" {
		t.Fatalf("store.persisted = %+v, want one persist with Engine=django", store.persisted)
	}
	if len(store.applied) != 0 {
		t.Errorf("ApplyDiscovery called %d time(s), want 0 for a non-discovery field", len(store.applied))
	}
	if m.discoveryState == discoveryLoading {
		t.Error("discovery was re-run for a non-discovery field change, want it left alone")
	}
}

// TestRunAll_NoSelection_PassesDiscoveredRootLabels proves the "run all"
// path (pressing run with nothing selected) now drives the engine with the
// discovered root module ids -- not an empty selection -- so the engine
// loads modules by their import-correct ids instead of delegating to its own
// (path-broken) directory-walk discovery.
func TestRunAll_NoSelection_PassesDiscoveredRootLabels(t *testing.T) {
	runner := &fakeTestRunner{}
	m := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, runner)
	updated, _ := m.Update(treeDiscoveredMsg{tree: smallDiscoveredTree()})
	m = updated.(Model)

	// Press run with no tree selection.
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("run key produced no command")
	}
	cmd() // executes startRunCmd -> fakeTestRunner.Start records the selection

	got := runner.lastSelection()
	want := []string{"app1.tests"} // smallDiscoveredTree's single root module id
	if len(got) != 1 || got[0] != want[0] {
		t.Errorf("run-all selection = %v, want the discovered root labels %v", got, want)
	}
}

// TestSettings_NoStore_EditIsReadOnly proves a nil SettingsStore (WithSettings
// never called) leaves the panel editable in-view but never applies/persists
// -- the graceful no-op contract.
func TestSettings_NoStore_EditIsReadOnly(t *testing.T) {
	m := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{})
	updated, _ := m.Update(treeDiscoveredMsg{tree: smallDiscoveredTree()})
	m = updated.(Model)
	m.screen = ScreenSettings

	m = enterSourceRootsList(m)
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	m = updated.(Model)
	m = sendRunes(m, "BackEnd/apps")
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)

	// The value is edited in-view, but with no store there is nothing to
	// apply/persist and discovery is not disturbed.
	if got := m.settingsScreen.Values().SourceRoots; len(got) != 1 || got[0] != "BackEnd/apps" {
		t.Errorf("settings SourceRoots = %v, want [BackEnd/apps] shown in-view", got)
	}
	if m.discoveryState != discoveryReady {
		t.Errorf("discoveryState = %v, want discoveryReady (no re-discovery without a store)", m.discoveryState)
	}
}
