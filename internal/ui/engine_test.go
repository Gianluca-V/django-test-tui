package ui

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// fakeEngineSelector is a test double for EngineSelector -- internal/ui
// depends only on this interface, never internal/engine's concrete
// Engine type, so tests never construct a real engine.Engine.
type fakeEngineSelector struct {
	err      error
	selected string
	calls    int
}

func (f *fakeEngineSelector) SelectEngine(name string) error {
	f.calls++
	f.selected = name
	return f.err
}

// TestModel_WindowSizeMsg_NoEngineChoices_DoesNotPanic is a regression
// guard: a real tea.Program always sends tea.WindowSizeMsg on startup,
// even for the overwhelming majority of projects that never trigger the
// engine picker at all. enginePickerScreen must be seeded with a real
// enginepicker.New (a valid, safely-resizable list.Model), not the Go zero
// value -- mirrors pickerScreen/historyScreen's own NewModel seeding.
func TestModel_WindowSizeMsg_NoEngineChoices_DoesNotPanic(t *testing.T) {
	m := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{})

	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = updated.(Model)

	if m.width != 100 || m.height != 30 {
		t.Fatalf("width/height = %d/%d, want 100/30", m.width, m.height)
	}
}

// TestModel_WithEngineChoices_ShowsEnginePickerBeforeDiscovery covers the
// coexistence flow's entry point (spec: engine-selection, "Coexistence
// prompt"): a non-empty choices list must show the engine-picker screen
// and withhold discovery until a choice is confirmed.
func TestModel_WithEngineChoices_ShowsEnginePickerBeforeDiscovery(t *testing.T) {
	m := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{}).
		WithEngineChoices([]string{"django", "pytest"}, &fakeEngineSelector{})

	if m.screen != ScreenEnginePicker {
		t.Fatalf("screen = %v, want ScreenEnginePicker", m.screen)
	}
	view := m.View()
	if !strings.Contains(view, "django") || !strings.Contains(view, "pytest") {
		t.Errorf("View() = %q, want both engine choices listed", view)
	}

	// No discoverer/store/envResolver-independent Cmd is expected here (this
	// Model has neither a store nor an envResolver wired) -- the only
	// property under test is that discoverCmd is withheld, so a nil Init()
	// Cmd is itself a valid ("nothing dispatched yet") proof, not a failure.
	if cmd := m.Init(); cmd != nil {
		if _, ok := cmd().(treeDiscoveredMsg); ok {
			t.Fatal("Init() dispatched discovery immediately, want it withheld until the engine pick lands")
		}
	}
}

// TestModel_WithEngineChoices_Empty_LeavesModelUnchanged is the
// non-regression proof: an empty choices list (every pre-PR4 single-engine
// project) must leave discovery running immediately in Init, exactly as
// before -- no picker ever shown.
func TestModel_WithEngineChoices_Empty_LeavesModelUnchanged(t *testing.T) {
	m := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{}).
		WithEngineChoices(nil, &fakeEngineSelector{})

	if m.screen != ScreenDiscovery {
		t.Fatalf("screen = %v, want ScreenDiscovery (no coexistence)", m.screen)
	}

	cmd := m.Init()
	if cmd == nil {
		t.Fatal("Init() cmd = nil, want a discovery command")
	}
	msg := cmd()
	if _, ok := msg.(treeDiscoveredMsg); !ok {
		t.Fatalf("Init() cmd() = %T, want treeDiscoveredMsg (discovery runs immediately)", msg)
	}
}

// TestModel_EnginePickerConfirm_SelectsEngineThenDiscovers drives the full
// coexistence flow: confirm a choice on the picker -> the selector is
// called with it -> discovery then runs and populates the tree, mirroring
// the design's "picker resolves before Discovery ever runs" contract.
func TestModel_EnginePickerConfirm_SelectsEngineThenDiscovers(t *testing.T) {
	selector := &fakeEngineSelector{}
	m := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{}).
		WithEngineChoices([]string{"django", "pytest"}, selector)

	// Move the list selection to "pytest" (second item) and confirm.
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = updated.(Model)
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)

	if m.screen != ScreenDiscovery {
		t.Fatalf("screen after confirming = %v, want ScreenDiscovery", m.screen)
	}
	if cmd == nil {
		t.Fatal("Update() cmd = nil after confirming, want the engine-selection dispatch")
	}

	// selectEngineCmd is a tea.Cmd -- SelectEngine only runs once it is
	// actually invoked (mirrors every other injected-interface Cmd in this
	// package), not merely returned from Update.
	msg := cmd()
	if selector.calls != 1 || selector.selected != "pytest" {
		t.Fatalf("selector calls=%d selected=%q, want 1 call with %q", selector.calls, selector.selected, "pytest")
	}
	selMsg, ok := msg.(engineSelectedMsg)
	if !ok {
		t.Fatalf("Update() cmd() = %T, want engineSelectedMsg", msg)
	}
	if selMsg.err != nil {
		t.Fatalf("engineSelectedMsg.err = %v, want nil", selMsg.err)
	}

	updated, discCmd := m.Update(selMsg)
	m = updated.(Model)
	if discCmd == nil {
		t.Fatal("Update(engineSelectedMsg) cmd = nil, want discoverCmd to fire")
	}
	discMsg := discCmd()
	if _, ok := discMsg.(treeDiscoveredMsg); !ok {
		t.Fatalf("discCmd() = %T, want treeDiscoveredMsg", discMsg)
	}

	final, _ := m.Update(discMsg)
	fm := final.(Model)
	if fm.discoveryState != discoveryReady {
		t.Fatalf("discoveryState after post-pick discovery = %v, want discoveryReady", fm.discoveryState)
	}
}

// TestModel_EnginePickerConfirm_SelectorError_ShowsDiscoveryError covers
// the defensive error path: if SelectEngine itself fails (e.g. an
// unrecognized name -- should never happen in practice since the picker
// only ever offers names the composition root produced), the failure must
// surface as the discovery screen's actionable error, not a crash or a
// silently stuck picker.
func TestModel_EnginePickerConfirm_SelectorError_ShowsDiscoveryError(t *testing.T) {
	wantErr := errors.New("boom")
	selector := &fakeEngineSelector{err: wantErr}
	m := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{}).
		WithEngineChoices([]string{"django", "pytest"}, selector)

	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	msg := cmd()

	final, _ := m.Update(msg)
	fm := final.(Model)
	if fm.discoveryState != discoveryError {
		t.Fatalf("discoveryState = %v, want discoveryError", fm.discoveryState)
	}
	if fm.discoveryErr == nil || fm.discoveryErr.Error() != "boom" {
		t.Fatalf("discoveryErr = %v, want %v", fm.discoveryErr, wantErr)
	}
}
