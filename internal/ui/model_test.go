package ui

import (
	"bytes"
	"errors"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/exp/teatest"

	"github.com/gianluca-v/django-test-tui/internal/discovery"
)

// fakeDiscoverer is a test double for Discoverer -- internal/ui depends
// only on the Discoverer interface, never a concrete discovery
// implementation, so tests never spawn a real Python interpreter.
type fakeDiscoverer struct {
	tree discovery.Tree
	err  error
}

func (f fakeDiscoverer) Discover() (discovery.Tree, error) {
	return f.tree, f.err
}

func smallDiscoveredTree() discovery.Tree {
	return discovery.Tree{
		Modules: []discovery.ModuleNode{
			{
				ID:   "app1.tests",
				Path: "app1/tests.py",
				Classes: []discovery.ClassNode{
					{
						ID:   "app1.tests.FooTest",
						Name: "FooTest",
						Methods: []discovery.MethodNode{
							{ID: "app1.tests.FooTest.test_a", Name: "test_a"},
							{ID: "app1.tests.FooTest.test_b", Name: "test_b"},
						},
					},
				},
			},
		},
	}
}

// TestModelUpdateQuit verifies that the root Model requests a quit command
// in response to the global quit keybindings, without needing a running
// program.
func TestModelUpdateQuit(t *testing.T) {
	tests := []struct {
		name string
		msg  tea.KeyMsg
	}{
		{name: "ctrl+c quits", msg: tea.KeyMsg{Type: tea.KeyCtrlC}},
		{name: "q quits", msg: tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := NewModel(fakeDiscoverer{})

			_, cmd := m.Update(tt.msg)
			if cmd == nil {
				t.Fatalf("Update() cmd = nil, want tea.Quit")
			}

			msg := cmd()
			if _, ok := msg.(tea.QuitMsg); !ok {
				t.Fatalf("Update() cmd() = %T, want tea.QuitMsg", msg)
			}
		})
	}
}

// TestModelInteractiveQuit drives the root Model through a real tea.Program
// via teatest and asserts the program terminates on ctrl+c.
func TestModelInteractiveQuit(t *testing.T) {
	tm := teatest.NewTestModel(t, NewModel(fakeDiscoverer{}))

	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})

	tm.WaitFinished(t, teatest.WithFinalTimeout(2*time.Second))
}

// TestModel_Init_DiscoversTreeOnSuccess proves the wiring described by the
// task: Init() returns a tea.Cmd that calls the injected Discoverer, and
// feeding its resulting message back into Update populates the tree
// sub-model and flips discovery state to ready.
func TestModel_Init_DiscoversTreeOnSuccess(t *testing.T) {
	m := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()})

	if m.discoveryState != discoveryLoading {
		t.Fatalf("initial discoveryState = %v, want discoveryLoading", m.discoveryState)
	}

	cmd := m.Init()
	if cmd == nil {
		t.Fatalf("Init() cmd = nil, want a discovery command")
	}

	msg := cmd()
	if _, ok := msg.(treeDiscoveredMsg); !ok {
		t.Fatalf("Init() cmd() = %T, want treeDiscoveredMsg", msg)
	}

	updated, _ := m.Update(msg)
	mm := updated.(Model)

	if mm.discoveryState != discoveryReady {
		t.Fatalf("discoveryState after successful discovery = %v, want discoveryReady", mm.discoveryState)
	}

	rows := mm.tree.VisibleRows()
	if len(rows) == 0 {
		t.Fatalf("tree.VisibleRows() is empty after successful discovery, want the discovered nodes")
	}
	if rows[0].ID != "app1.tests" {
		t.Errorf("rows[0].ID = %q, want %q", rows[0].ID, "app1.tests")
	}
}

// TestModel_Update_DiscoveryError_ShowsActionableMessage covers the spec
// scenario "No project found": a discovery failure must render an
// actionable message, not crash or show a blank screen.
func TestModel_Update_DiscoveryError_ShowsActionableMessage(t *testing.T) {
	wantErr := errors.New("no manage.py found in this directory")
	m := NewModel(fakeDiscoverer{err: wantErr})

	updated, cmd := m.Update(treeDiscoveredMsg{err: wantErr})
	if cmd != nil {
		t.Fatalf("Update() on discovery error returned a non-nil cmd, want nil")
	}
	mm := updated.(Model)

	if mm.discoveryState != discoveryError {
		t.Fatalf("discoveryState after failed discovery = %v, want discoveryError", mm.discoveryState)
	}

	view := mm.View()
	if !bytes.Contains([]byte(view), []byte(wantErr.Error())) {
		t.Fatalf("View() = %q, want it to contain the actionable error %q", view, wantErr.Error())
	}
}

// TestModel_ScreenCycling_NextAndPrev covers the "tui-shell" screen
// routing requirement: tab/shift+tab cycle discovery -> run -> verbose and
// back.
func TestModel_ScreenCycling_NextAndPrev(t *testing.T) {
	m := NewModel(fakeDiscoverer{})
	if m.screen != ScreenDiscovery {
		t.Fatalf("initial screen = %v, want ScreenDiscovery", m.screen)
	}

	next := func(mm Model) Model {
		updated, _ := mm.Update(tea.KeyMsg{Type: tea.KeyTab})
		return updated.(Model)
	}
	prev := func(mm Model) Model {
		updated, _ := mm.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
		return updated.(Model)
	}

	m = next(m)
	if m.screen != ScreenRun {
		t.Fatalf("after 1 tab, screen = %v, want ScreenRun", m.screen)
	}
	m = next(m)
	if m.screen != ScreenVerbose {
		t.Fatalf("after 2 tabs, screen = %v, want ScreenVerbose", m.screen)
	}
	m = next(m)
	if m.screen != ScreenDiscovery {
		t.Fatalf("after 3 tabs, screen = %v, want wraparound to ScreenDiscovery", m.screen)
	}

	m = prev(m)
	if m.screen != ScreenVerbose {
		t.Fatalf("after 1 shift+tab from Discovery, screen = %v, want wraparound to ScreenVerbose", m.screen)
	}
}

// TestModel_KeyRouting_OnlyReachesTreeOnDiscoveryScreen proves messages are
// only routed to the tree sub-model while it is the active screen -- the
// root model's Update must not leak key events into an inactive screen's
// state.
func TestModel_KeyRouting_OnlyReachesTreeOnDiscoveryScreen(t *testing.T) {
	m := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()})
	updated, _ := m.Update(treeDiscoveredMsg{tree: smallDiscoveredTree()})
	m = updated.(Model)

	// Switch away from the discovery screen, then send a tree-only key
	// (space toggles selection).
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m = updated.(Model)
	if m.screen != ScreenRun {
		t.Fatalf("screen = %v, want ScreenRun", m.screen)
	}

	beforeRows := m.tree.VisibleRows()
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeySpace})
	m = updated.(Model)
	afterRows := m.tree.VisibleRows()

	if len(beforeRows) == 0 || len(afterRows) == 0 {
		t.Fatalf("expected non-empty tree rows, got before=%d after=%d", len(beforeRows), len(afterRows))
	}
	if beforeRows[0].Sel != afterRows[0].Sel {
		t.Fatalf("space key on ScreenRun mutated the tree selection (before=%v after=%v), want it ignored", beforeRows[0].Sel, afterRows[0].Sel)
	}

	// Switch back to discovery (one shift+tab: Run -> Discovery is the
	// direct inverse of the earlier Discovery -> Run tab press): the same
	// key must now reach the tree.
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	m = updated.(Model)
	if m.screen != ScreenDiscovery {
		t.Fatalf("screen = %v, want ScreenDiscovery", m.screen)
	}

	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeySpace})
	m = updated.(Model)
	gotRows := m.tree.VisibleRows()
	if gotRows[0].Sel == beforeRows[0].Sel {
		t.Fatalf("space key on ScreenDiscovery did not reach the tree: Sel = %v, want it toggled", gotRows[0].Sel)
	}
}

// TestModel_Navigation_StateRetainedAcrossScreenSwitches is the teatest
// navigation flow required by task 1d.2: switching discovery/run/verbose
// screens must not lose the discovery screen's tree cursor state.
func TestModel_Navigation_StateRetainedAcrossScreenSwitches(t *testing.T) {
	tm := teatest.NewTestModel(
		t,
		NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}),
		teatest.WithInitialTermSize(80, 24),
	)

	// The module row renders its file path (Path), not its dotted id, so
	// "app1/tests.py" -- not "app1.tests" -- is what actually appears in
	// the rendered tree view.
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("app1/tests.py"))
	}, teatest.WithDuration(2*time.Second))

	// Move the tree cursor down once (onto the FooTest class row) before
	// switching screens away.
	tm.Send(tea.KeyMsg{Type: tea.KeyDown})

	tm.Send(tea.KeyMsg{Type: tea.KeyTab})
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("run screen"))
	}, teatest.WithDuration(2*time.Second))

	tm.Send(tea.KeyMsg{Type: tea.KeyTab})
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("verbose screen"))
	}, teatest.WithDuration(2*time.Second))

	tm.Send(tea.KeyMsg{Type: tea.KeyTab})
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("app1/tests.py"))
	}, teatest.WithDuration(2*time.Second))

	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(2*time.Second))

	final := tm.FinalModel(t).(Model)
	if final.tree.Cursor() != 1 {
		t.Fatalf("tree cursor after round-tripping through run/verbose screens = %d, want 1 (state lost on screen switch)", final.tree.Cursor())
	}
}
