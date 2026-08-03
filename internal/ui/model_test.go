package ui

import (
	"bytes"
	"errors"
	"strings"
	"sync"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/exp/teatest"

	"github.com/gianluca-v/django-test-tui/internal/discovery"
	"github.com/gianluca-v/django-test-tui/internal/environment"
	"github.com/gianluca-v/django-test-tui/internal/pyshim"
	"github.com/gianluca-v/django-test-tui/internal/runner/textparse"
	"github.com/gianluca-v/django-test-tui/internal/ui/fallback"
	"github.com/gianluca-v/django-test-tui/internal/ui/runscreen"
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

// fakeRunHandle is a test double for RunHandle -- internal/ui depends only
// on this interface, never internal/runner's concrete *runner.Run, so
// tests never spawn a real subprocess.
type fakeRunHandle struct {
	events   chan pyshim.Event
	done     chan struct{}
	fallback chan pyshim.FallbackSignal

	mu          sync.Mutex
	cancelCalls int
}

func newFakeRunHandle() *fakeRunHandle {
	return &fakeRunHandle{
		events:   make(chan pyshim.Event, 16),
		done:     make(chan struct{}),
		fallback: make(chan pyshim.FallbackSignal, 1),
	}
}

func (f *fakeRunHandle) Events() <-chan pyshim.Event               { return f.events }
func (f *fakeRunHandle) Done() <-chan struct{}                     { return f.done }
func (f *fakeRunHandle) Fallback() <-chan pyshim.FallbackSignal    { return f.fallback }
func (f *fakeRunHandle) triggerFallback(sig pyshim.FallbackSignal) { f.fallback <- sig }

func (f *fakeRunHandle) Cancel() error {
	f.mu.Lock()
	f.cancelCalls++
	f.mu.Unlock()
	return nil
}

func (f *fakeRunHandle) cancelCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cancelCalls
}

// closeEvents closes the events channel, simulating the run reaching its
// terminal (reader-goroutines-exited) state.
func (f *fakeRunHandle) closeEvents() { close(f.events) }

// fakeFallbackHandle is a test double for FallbackHandle -- internal/ui
// depends only on this interface, never internal/runner's concrete
// *runner.FallbackRun, so tests never spawn a real subprocess.
type fakeFallbackHandle struct {
	done    chan struct{}
	summary textparse.Summary
	err     error

	mu          sync.Mutex
	cancelCalls int
}

func newFakeFallbackHandle(summary textparse.Summary, err error) *fakeFallbackHandle {
	h := &fakeFallbackHandle{done: make(chan struct{}), summary: summary, err: err}
	close(h.done)
	return h
}

// newRunningFakeFallbackHandle returns a fakeFallbackHandle whose Done()
// channel is deliberately left open, simulating a confirmed fallback
// re-run still in fallback.PhaseRunning -- used by tests exercising
// Cancel() while the fallback run is in flight (see
// TestModel_QuitDuringFallbackRunning_CancelsFallbackHandle).
func newRunningFakeFallbackHandle() *fakeFallbackHandle {
	return &fakeFallbackHandle{done: make(chan struct{})}
}

func (f *fakeFallbackHandle) Done() <-chan struct{}              { return f.done }
func (f *fakeFallbackHandle) Result() (textparse.Summary, error) { return f.summary, f.err }

func (f *fakeFallbackHandle) Cancel() error {
	f.mu.Lock()
	f.cancelCalls++
	f.mu.Unlock()
	return nil
}

func (f *fakeFallbackHandle) cancelCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cancelCalls
}

// fakeTestRunner is a test double for TestRunner -- internal/ui depends
// only on this interface, never internal/runner's concrete spawn pipeline,
// so tests never spawn a real subprocess.
type fakeTestRunner struct {
	handle RunHandle
	err    error

	fallbackHandle FallbackHandle
	fallbackErr    error

	mu                      sync.Mutex
	startedWith             [][]string
	startedProfiles         []environment.Profile
	startedFallbackWith     [][]string
	startedFallbackProfiles []environment.Profile
}

func (f *fakeTestRunner) Start(selection []string, profile environment.Profile) (RunHandle, error) {
	f.mu.Lock()
	f.startedWith = append(f.startedWith, append([]string(nil), selection...))
	f.startedProfiles = append(f.startedProfiles, profile)
	handle := f.handle
	f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	return handle, nil
}

func (f *fakeTestRunner) StartFallback(selection []string, profile environment.Profile) (FallbackHandle, error) {
	f.mu.Lock()
	f.startedFallbackWith = append(f.startedFallbackWith, append([]string(nil), selection...))
	f.startedFallbackProfiles = append(f.startedFallbackProfiles, profile)
	handle := f.fallbackHandle
	f.mu.Unlock()
	if f.fallbackErr != nil {
		return nil, f.fallbackErr
	}
	return handle, nil
}

// lastProfile returns the environment.Profile passed to the most recent
// Start() call, or the zero value if Start was never called.
func (f *fakeTestRunner) lastProfile() environment.Profile {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.startedProfiles) == 0 {
		return environment.Profile{}
	}
	return f.startedProfiles[len(f.startedProfiles)-1]
}

// lastFallbackProfile returns the environment.Profile passed to the most
// recent StartFallback() call, or the zero value if it was never called.
func (f *fakeTestRunner) lastFallbackProfile() environment.Profile {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.startedFallbackProfiles) == 0 {
		return environment.Profile{}
	}
	return f.startedFallbackProfiles[len(f.startedFallbackProfiles)-1]
}

func (f *fakeTestRunner) setFallbackHandle(h FallbackHandle) {
	f.mu.Lock()
	f.fallbackHandle = h
	f.mu.Unlock()
}

func (f *fakeTestRunner) fallbackStartCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.startedFallbackWith)
}

func (f *fakeTestRunner) lastFallbackSelection() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.startedFallbackWith) == 0 {
		return nil
	}
	return f.startedFallbackWith[len(f.startedFallbackWith)-1]
}

// setHandle swaps the handle returned by the next Start() call -- used by
// rerun-failed tests that need a second, freshly-open events channel for
// the rerun (the first run's fakeRunHandle already had its channel closed
// to reach a terminal state).
func (f *fakeTestRunner) setHandle(h RunHandle) {
	f.mu.Lock()
	f.handle = h
	f.mu.Unlock()
}

func (f *fakeTestRunner) startCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.startedWith)
}

func (f *fakeTestRunner) lastSelection() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.startedWith) == 0 {
		return nil
	}
	return f.startedWith[len(f.startedWith)-1]
}

func smallDiscoveredTree() discovery.Tree {
	return discovery.Tree{
		Engine: discovery.EngineDjango,
		Roots: []discovery.Node{
			{
				ID: "app1.tests", Label: "app1/tests.py", Kind: discovery.KindModule,
				Children: []discovery.Node{
					{
						ID: "app1.tests.FooTest", Label: "FooTest", Kind: discovery.KindClass,
						Children: []discovery.Node{
							{ID: "app1.tests.FooTest.test_a", Label: "test_a", Kind: discovery.KindMethod},
							{ID: "app1.tests.FooTest.test_b", Label: "test_b", Kind: discovery.KindMethod},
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
			m := NewModel(fakeDiscoverer{}, &fakeTestRunner{})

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
	tm := teatest.NewTestModel(t, NewModel(fakeDiscoverer{}, &fakeTestRunner{}))

	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})

	tm.WaitFinished(t, teatest.WithFinalTimeout(e2eFinalTimeout))
}

// TestModel_Init_DiscoversTreeOnSuccess proves the wiring described by the
// task: Init() returns a tea.Cmd that calls the injected Discoverer, and
// feeding its resulting message back into Update populates the tree
// sub-model and flips discovery state to ready.
func TestModel_Init_DiscoversTreeOnSuccess(t *testing.T) {
	m := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{})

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
	m := NewModel(fakeDiscoverer{err: wantErr}, &fakeTestRunner{})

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
// routing requirement: tab/shift+tab cycle discovery -> run -> verbose ->
// history and back. History was added to the cycle in PR2 (run-history);
// this test was updated accordingly -- see design: "Screen/navigation".
func TestModel_ScreenCycling_NextAndPrev(t *testing.T) {
	m := NewModel(fakeDiscoverer{}, &fakeTestRunner{})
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
	if m.screen != ScreenEnvironment {
		t.Fatalf("after 1 tab, screen = %v, want ScreenEnvironment", m.screen)
	}
	m = next(m)
	if m.screen != ScreenRun {
		t.Fatalf("after 2 tabs, screen = %v, want ScreenRun", m.screen)
	}
	m = next(m)
	if m.screen != ScreenVerbose {
		t.Fatalf("after 3 tabs, screen = %v, want ScreenVerbose", m.screen)
	}
	m = next(m)
	if m.screen != ScreenHistory {
		t.Fatalf("after 4 tabs, screen = %v, want ScreenHistory", m.screen)
	}
	m = next(m)
	if m.screen != ScreenSettings {
		t.Fatalf("after 5 tabs, screen = %v, want ScreenSettings", m.screen)
	}
	m = next(m)
	if m.screen != ScreenCoverage {
		t.Fatalf("after 6 tabs, screen = %v, want ScreenCoverage", m.screen)
	}
	m = next(m)
	if m.screen != ScreenDiscovery {
		t.Fatalf("after 7 tabs, screen = %v, want wraparound to ScreenDiscovery", m.screen)
	}

	m = prev(m)
	if m.screen != ScreenCoverage {
		t.Fatalf("after 1 shift+tab from Discovery, screen = %v, want wraparound to ScreenCoverage", m.screen)
	}
}

// TestModel_KeyRouting_OnlyReachesTreeOnDiscoveryScreen proves messages are
// only routed to the tree sub-model while it is the active screen -- the
// root model's Update must not leak key events into an inactive screen's
// state.
func TestModel_KeyRouting_OnlyReachesTreeOnDiscoveryScreen(t *testing.T) {
	m := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{})
	updated, _ := m.Update(treeDiscoveredMsg{tree: smallDiscoveredTree()})
	m = updated.(Model)

	// Switch away from the discovery screen (two tabs: Environment was
	// added to the tab cycle in PR3, one stop before Run), then send a
	// tree-only key (space toggles selection).
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m = updated.(Model)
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

	// Switch back to discovery (two shift+tabs: Run -> Environment ->
	// Discovery is the direct inverse of the earlier Discovery ->
	// Environment -> Run tab presses): the same key must now reach the
	// tree.
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	m = updated.(Model)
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
// navigation flow required by task 1d.2: switching discovery/environment/
// run/verbose/history screens must not lose the discovery screen's tree
// cursor state. History was added to the tab cycle in PR2 (run-history);
// Environment was added in PR3 (environment manager) -- this test was
// extended accordingly, one more tab stop before wrapping back to
// Discovery.
func TestModel_Navigation_StateRetainedAcrossScreenSwitches(t *testing.T) {
	tm := teatest.NewTestModel(
		t,
		NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{}),
		teatest.WithInitialTermSize(80, 24),
	)

	// The module row renders its file path (Path), not its dotted id, so
	// "app1/tests.py" -- not "app1.tests" -- is what actually appears in
	// the rendered tree view.
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("app1/tests.py"))
	}, teatest.WithDuration(e2eWaitTimeout))

	// Move the tree cursor down once (onto the FooTest class row) before
	// switching screens away.
	tm.Send(tea.KeyMsg{Type: tea.KeyDown})

	tm.Send(tea.KeyMsg{Type: tea.KeyTab})
	// No environment resolver is wired in this test (navigation only) --
	// the picker screen's seeded "loaded, zero interpreters" default (see
	// NewModel) renders its empty-detection state.
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("no Python interpreter found"))
	}, teatest.WithDuration(e2eWaitTimeout))

	tm.Send(tea.KeyMsg{Type: tea.KeyTab})
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("no run yet"))
	}, teatest.WithDuration(e2eWaitTimeout))

	tm.Send(tea.KeyMsg{Type: tea.KeyTab})
	// The verbose screen placeholder string was replaced by a real
	// verbose.Model.View() in 1f (same class of adaptation as PR1e's
	// "run screen" -> "no run yet" fix) -- its idle state (no test
	// selected yet) is what actually appears here.
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("no test selected"))
	}, teatest.WithDuration(e2eWaitTimeout))

	tm.Send(tea.KeyMsg{Type: tea.KeyTab})
	// No store is wired in this test (navigation only) -- the history
	// screen's seeded "loaded, empty" default (see NewModel) renders its
	// empty-history state.
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("no runs yet"))
	}, teatest.WithDuration(e2eWaitTimeout))

	tm.Send(tea.KeyMsg{Type: tea.KeyTab})
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("app1/tests.py"))
	}, teatest.WithDuration(e2eWaitTimeout))

	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(e2eFinalTimeout))

	final := tm.FinalModel(t).(Model)
	if final.tree.Cursor() != 1 {
		t.Fatalf("tree cursor after round-tripping through run/verbose screens = %d, want 1 (state lost on screen switch)", final.tree.Cursor())
	}
}

// readyModel builds a Model whose discovery has already completed
// successfully against smallDiscoveredTree(), saving every live-results
// test from repeating the Init/treeDiscoveredMsg dance.
func readyModel(runner TestRunner) Model {
	m := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, runner)
	updated, _ := m.Update(treeDiscoveredMsg{tree: smallDiscoveredTree()})
	return updated.(Model)
}

func pressRune(m Model, r rune) (Model, tea.Cmd) {
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	return updated.(Model), cmd
}

// TestModel_RunSelectedKey_StartsRunWithTreeSelection covers "Selection ->
// run request": pressing 'r' on a ready Discovery screen translates the
// tree's current selection into a manage.py selection via
// tree.SelectedLabels, dispatches it through the injected TestRunner, and
// (once the resulting runStartedMsg is applied) switches to the Run screen
// with a live runscreen.Model in StateRunning.
func TestModel_RunSelectedKey_StartsRunWithTreeSelection(t *testing.T) {
	runner := &fakeTestRunner{handle: newFakeRunHandle()}
	m := readyModel(runner)

	// Select the whole app1.tests module (cursor starts there).
	m, _ = pressRune(m, ' ')

	m, cmd := pressRune(m, 'r')
	if cmd == nil {
		t.Fatalf("Update() on 'r' with a ready selection returned a nil cmd, want startRunCmd")
	}

	msg := cmd()
	started, ok := msg.(runStartedMsg)
	if !ok {
		t.Fatalf("cmd() = %T, want runStartedMsg", msg)
	}
	if runner.startCount() != 1 {
		t.Fatalf("runner.startCount() = %d, want 1", runner.startCount())
	}
	if got := runner.lastSelection(); len(got) != 1 || got[0] != "app1.tests" {
		t.Fatalf("runner.lastSelection() = %v, want [app1.tests]", got)
	}

	updated, cmd := m.Update(started)
	m = updated.(Model)
	if m.screen != ScreenRun {
		t.Fatalf("screen after a successful run start = %v, want ScreenRun", m.screen)
	}
	if m.runScreen.State() != runscreen.StateRunning {
		t.Fatalf("runScreen.State() = %v, want StateRunning", m.runScreen.State())
	}
	if cmd == nil {
		t.Fatalf("Update(runStartedMsg) returned a nil cmd, want a batch kicking off WaitForEvents+spinner")
	}
}

// TestModel_RunSelectedKey_EmptySelection_RunsEverything proves that
// pressing 'r' with nothing selected in the tree runs the whole suite -- now
// by passing the discovered root module ids explicitly (rather than an empty
// selection), so the engine loads each module by its import-correct id
// instead of delegating to its own directory-walk discovery (which breaks
// for sys.path-manipulating projects; see discovery.source_roots).
func TestModel_RunSelectedKey_EmptySelection_RunsEverything(t *testing.T) {
	runner := &fakeTestRunner{handle: newFakeRunHandle()}
	m := readyModel(runner)

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	if cmd == nil {
		t.Fatalf("Update() on 'r' with no selection returned a nil cmd, want startRunCmd")
	}
	cmd()

	// readyModel's tree is smallDiscoveredTree, whose single root module id
	// is "app1.tests".
	if got := runner.lastSelection(); len(got) != 1 || got[0] != "app1.tests" {
		t.Fatalf("runner.lastSelection() = %v, want the discovered root labels [app1.tests]", got)
	}
}

// TestModel_RunSelectedKey_NoOp_WhenDiscoveryNotReady proves the
// keybinding is inert before discovery has produced a tree to select from.
func TestModel_RunSelectedKey_NoOp_WhenDiscoveryNotReady(t *testing.T) {
	runner := &fakeTestRunner{handle: newFakeRunHandle()}
	m := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, runner) // still discoveryLoading

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	if cmd != nil {
		t.Fatalf("Update() on 'r' before discovery is ready returned a non-nil cmd, want nil")
	}
	if runner.startCount() != 0 {
		t.Fatalf("runner.startCount() = %d, want 0", runner.startCount())
	}
}

// TestModel_RunSelectedKey_NoOp_WhileRunInProgress covers the design's
// "synchronous teardown before a new run starts": the UI must refuse to
// dispatch a second run while the current one hasn't reached a terminal
// state.
func TestModel_RunSelectedKey_NoOp_WhileRunInProgress(t *testing.T) {
	handle := newFakeRunHandle()
	runner := &fakeTestRunner{handle: handle}
	m := readyModel(runner)

	m, cmd := pressRune(m, 'r')
	started := cmd().(runStartedMsg)
	updated, _ := m.Update(started)
	m = updated.(Model)
	if m.runScreen.State() != runscreen.StateRunning {
		t.Fatalf("precondition: runScreen.State() = %v, want StateRunning", m.runScreen.State())
	}

	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	if cmd != nil {
		t.Fatalf("Update() on 'r' while a run is in progress returned a non-nil cmd, want nil (no overlapping runs)")
	}
	if runner.startCount() != 1 {
		t.Fatalf("runner.startCount() = %d, want 1 (a second 'r' must not start a second run)", runner.startCount())
	}
}

// TestModel_RunEventRouting_UpdatesEvenWhenScreenNotActive covers the
// design's "Run-event routing when the Run screen is NOT active": run
// events must keep updating run state even after the user navigates to a
// different screen, so switching back later shows current progress rather
// than stale state.
func TestModel_RunEventRouting_UpdatesEvenWhenScreenNotActive(t *testing.T) {
	handle := newFakeRunHandle()
	runner := &fakeTestRunner{handle: handle}
	m := readyModel(runner)

	m, cmd := pressRune(m, 'r')
	started := cmd().(runStartedMsg)
	updated, _ := m.Update(started)
	m = updated.(Model)
	if m.screen != ScreenRun {
		t.Fatalf("screen after run start = %v, want ScreenRun", m.screen)
	}

	// Navigate away from the run screen.
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m = updated.(Model)
	if m.screen != ScreenVerbose {
		t.Fatalf("screen after tab from Run = %v, want ScreenVerbose", m.screen)
	}

	updated, _ = m.Update(runscreen.EventBatchMsg{
		Gen:    m.runGen,
		Events: []pyshim.Event{{Event: pyshim.EventTestStart, ID: "app1.tests"}},
	})
	m = updated.(Model)

	rows := m.runScreen.Rows()
	if len(rows) == 0 || rows[0].Status != runscreen.StatusRunning {
		t.Fatalf("runScreen rows after an event while on a different screen = %+v, want the first row Running (events must keep updating run state off-screen)", rows)
	}
}

// TestModel_CancelKey_DispatchesCancelAndMarksRequested covers the
// design's cancel flow: keypress -> RunHandle.Cancel() dispatch, and once
// the channel subsequently closes, the run screen resolves to
// StateCancelled (not StateIncomplete) because the cancel was
// user-requested.
func TestModel_CancelKey_DispatchesCancelAndMarksRequested(t *testing.T) {
	handle := newFakeRunHandle()
	runner := &fakeTestRunner{handle: handle}
	m := readyModel(runner)

	m, cmd := pressRune(m, 'r')
	started := cmd().(runStartedMsg)
	updated, _ := m.Update(started)
	m = updated.(Model)

	updated, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'c'}})
	m = updated.(Model)
	if cmd == nil {
		t.Fatalf("Update() on 'c' during an active run returned a nil cmd, want the cancel dispatch cmd")
	}
	cmd()

	if handle.cancelCount() != 1 {
		t.Fatalf("handle.cancelCount() = %d, want 1", handle.cancelCount())
	}

	updated, _ = m.Update(runscreen.EventBatchMsg{Gen: m.runGen, Closed: true})
	m = updated.(Model)
	if m.runScreen.State() != runscreen.StateCancelled {
		t.Fatalf("runScreen.State() after cancel + closed channel = %v, want StateCancelled", m.runScreen.State())
	}
}

// TestModel_CancelKey_NoOp_WhenNoRunActive proves the cancel keybinding is
// inert when there is nothing to cancel.
func TestModel_CancelKey_NoOp_WhenNoRunActive(t *testing.T) {
	runner := &fakeTestRunner{handle: newFakeRunHandle()}
	m := readyModel(runner)

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'c'}})
	if cmd != nil {
		t.Fatalf("Update() on 'c' with no active run returned a non-nil cmd, want nil")
	}
}

// TestModel_CancelKey_NoActiveRun_SurfacesNote proves the inert cancel is
// not SILENT: a dead keypress with no explanation is indistinguishable from
// a broken cancel, so the no-op must say why nothing happened.
func TestModel_CancelKey_NoActiveRun_SurfacesNote(t *testing.T) {
	runner := &fakeTestRunner{handle: newFakeRunHandle()}
	m := readyModel(runner)

	m, _ = pressRune(m, 'c')
	if m.runNote == "" {
		t.Fatal("runNote is empty after pressing 'c' with no run in flight, want an explanation")
	}
	if !strings.Contains(m.runNote, "no run in flight") {
		t.Errorf("runNote = %q, want it to explain there is no run to cancel", m.runNote)
	}
}

// TestModel_CancelKey_AfterRunFinished_SurfacesNote covers the case a user
// actually hits on a fast suite: the run already reached a terminal state,
// so 'c' has nothing to kill. It must explain that rather than look broken.
func TestModel_CancelKey_AfterRunFinished_SurfacesNote(t *testing.T) {
	m := runningModel(t, &fakeTestRunner{handle: newFakeRunHandle()})

	updated, _ := m.Update(runscreen.EventBatchMsg{Gen: m.runGen, Closed: true})
	m = updated.(Model)

	m, _ = pressRune(m, 'c')
	if !strings.Contains(m.runNote, "no run in flight") {
		t.Errorf("runNote = %q, want an explanation that the run already finished", m.runNote)
	}
}

// TestModel_RerunSelectedKey_RerunsRowUnderCursor covers re-running ANY
// test, not just the failed ones: on a finished Run screen, 'R' re-runs
// exactly the test under the cursor -- no trip back to the discovery tree.
func TestModel_RerunSelectedKey_RerunsRowUnderCursor(t *testing.T) {
	m := runningModel(t, &fakeTestRunner{handle: newFakeRunHandle()})

	updated, _ := m.Update(runscreen.EventBatchMsg{Gen: m.runGen, Events: []pyshim.Event{
		{Event: pyshim.EventTestStart, ID: "app1.tests"},
		{Event: pyshim.EventTestEnd, ID: "app1.tests", Outcome: pyshim.OutcomePass, DurationMs: 7},
	}})
	m = updated.(Model)
	updated, _ = m.Update(runscreen.EventBatchMsg{Gen: m.runGen, Closed: true})
	m = updated.(Model)

	want := m.runScreen.SelectedID()
	if want == "" {
		t.Fatal("precondition: no row under the cursor on the run screen")
	}

	gen := m.runGen
	m, cmd := pressRune(m, 'R')
	if cmd == nil {
		t.Fatal("pressing 'R' on a finished run returned a nil cmd, want a rerun dispatch")
	}
	if m.runGen != gen+1 {
		t.Errorf("runGen = %d, want %d (a rerun must start a new generation)", m.runGen, gen+1)
	}

	started, ok := cmd().(runStartedMsg)
	if !ok {
		t.Fatalf("cmd() returned %T, want runStartedMsg", cmd())
	}
	if len(started.selection) != 1 || started.selection[0] != want {
		t.Errorf("rerun selection = %v, want exactly [%q]", started.selection, want)
	}
}

// TestModel_RerunSelectedKey_MidRun_IsIgnored proves 'R' cannot stack a
// second run on top of one still in flight.
func TestModel_RerunSelectedKey_MidRun_IsIgnored(t *testing.T) {
	m := runningModel(t, &fakeTestRunner{handle: newFakeRunHandle()})

	gen := m.runGen
	m, cmd := pressRune(m, 'R')
	if cmd != nil {
		t.Error("pressing 'R' during a live run returned a cmd, want nil")
	}
	if m.runGen != gen {
		t.Errorf("runGen = %d, want it unchanged at %d during a live run", m.runGen, gen)
	}
}

// TestModel_LiveResultsFlow_SelectRunUpdateComplete is the full teatest
// integration flow required by 1e: select a node in the discovery tree,
// trigger a run, observe live per-test status updates as fake NDJSON
// events arrive, and see the run reach its completed terminal state -- all
// driven through a real tea.Program via a fake TestRunner/RunHandle (no
// real subprocess).
func TestModel_LiveResultsFlow_SelectRunUpdateComplete(t *testing.T) {
	handle := newFakeRunHandle()
	runner := &fakeTestRunner{handle: handle}

	tm := teatest.NewTestModel(
		t,
		NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, runner),
		teatest.WithInitialTermSize(80, 24),
	)

	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("app1/tests.py"))
	}, teatest.WithDuration(e2eWaitTimeout))

	// Select the whole app1.tests module, then trigger a run.
	tm.Send(tea.KeyMsg{Type: tea.KeySpace})
	tm.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})

	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("running"))
	}, teatest.WithDuration(e2eWaitTimeout))

	handle.events <- pyshim.Event{Event: pyshim.EventSuiteBuilt, Total: 1}
	handle.events <- pyshim.Event{Event: pyshim.EventTestStart, ID: "app1.tests.FooTest.test_a"}
	handle.events <- pyshim.Event{Event: pyshim.EventTestEnd, ID: "app1.tests.FooTest.test_a", Outcome: pyshim.OutcomePass}

	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("[PASS] app1.tests.FooTest.test_a"))
	}, teatest.WithDuration(e2eWaitTimeout))

	handle.events <- pyshim.Event{Event: pyshim.EventRunEnd, Passed: 1}
	handle.closeEvents()

	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("completed:"))
	}, teatest.WithDuration(e2eWaitTimeout))

	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(e2eFinalTimeout))
}

// runningModel drives readyModel through a full run start and returns the
// resulting Model, already on ScreenRun with runScreen.State() ==
// StateRunning -- saving every verbose/rerun-failed test from repeating the
// select+run dance.
func runningModel(t *testing.T, runner TestRunner) Model {
	t.Helper()
	m := readyModel(runner)
	m, cmd := pressRune(m, 'r')
	started, ok := cmd().(runStartedMsg)
	if !ok {
		t.Fatalf("precondition: 'r' did not dispatch a runStartedMsg")
	}
	updated, _ := m.Update(started)
	return updated.(Model)
}

// TestModel_OpenDetailKey_OpensVerboseScreenFromRunScreenRow covers "open
// from run screen (enter on a test row)": pressing enter on the Run screen
// switches to the Verbose screen showing the currently-selected row's
// captured detail.
func TestModel_OpenDetailKey_OpensVerboseScreenFromRunScreenRow(t *testing.T) {
	handle := newFakeRunHandle()
	runner := &fakeTestRunner{handle: handle}
	m := runningModel(t, runner)

	updated, _ := m.Update(runscreen.EventBatchMsg{Gen: m.runGen, Events: []pyshim.Event{
		{Event: pyshim.EventTestStart, ID: "app1.tests"},
		{Event: pyshim.EventStdout, ID: "app1.tests", Data: "captured output\n"},
		{Event: pyshim.EventTestEnd, ID: "app1.tests", Outcome: pyshim.OutcomePass, DurationMs: 7},
	}})
	m = updated.(Model)

	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	if m.screen != ScreenVerbose {
		t.Fatalf("screen after enter on the Run screen = %v, want ScreenVerbose", m.screen)
	}
	if cmd != nil {
		t.Fatalf("Update() on enter (open detail) returned a non-nil cmd, want nil (no I/O involved)")
	}

	view := m.View()
	if !strings.Contains(view, "captured output") {
		t.Fatalf("View() after opening detail = %q, want the captured stdout visible", view)
	}
}

// TestModel_OpenDetailKey_NoOp_OutsideRunScreen proves enter is only
// intercepted as "open detail" while ScreenRun is active -- on the
// Discovery screen it must still reach the tree (its own expand/collapse
// binding), never accidentally open a stale verbose pane.
func TestModel_OpenDetailKey_NoOp_OutsideRunScreen(t *testing.T) {
	m := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{})
	updated, _ := m.Update(treeDiscoveredMsg{tree: smallDiscoveredTree()})
	m = updated.(Model)

	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	if m.screen != ScreenDiscovery {
		t.Fatalf("screen after enter on the Discovery screen = %v, want ScreenDiscovery (enter must reach the tree, not open-detail)", m.screen)
	}
}

// TestModel_BackKey_ReturnsToRunScreenFromVerbose covers "... and back":
// Esc on the Verbose screen returns to the Run screen.
func TestModel_BackKey_ReturnsToRunScreenFromVerbose(t *testing.T) {
	handle := newFakeRunHandle()
	runner := &fakeTestRunner{handle: handle}
	m := runningModel(t, runner)

	updated, _ := m.Update(runscreen.EventBatchMsg{Gen: m.runGen, Events: []pyshim.Event{
		{Event: pyshim.EventTestStart, ID: "app1.tests"},
		{Event: pyshim.EventTestEnd, ID: "app1.tests", Outcome: pyshim.OutcomePass},
	}})
	m = updated.(Model)

	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	if m.screen != ScreenVerbose {
		t.Fatalf("precondition: screen = %v, want ScreenVerbose", m.screen)
	}

	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = updated.(Model)
	if m.screen != ScreenRun {
		t.Fatalf("screen after esc on the Verbose screen = %v, want ScreenRun", m.screen)
	}
}

// verboseScreenWithSearchActive drives m (already running, one completed
// test row) through "open detail" then "/" to start the verbose search
// input, returning the resulting Model with verboseScreen.Searching() ==
// true.
func verboseScreenWithSearchActive(t *testing.T, m Model) Model {
	t.Helper()
	updated, _ := m.Update(runscreen.EventBatchMsg{Gen: m.runGen, Events: []pyshim.Event{
		{Event: pyshim.EventTestStart, ID: "app1.tests"},
		{Event: pyshim.EventTestEnd, ID: "app1.tests", Outcome: pyshim.OutcomePass},
	}})
	m = updated.(Model)

	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	if m.screen != ScreenVerbose {
		t.Fatalf("precondition: screen = %v, want ScreenVerbose", m.screen)
	}

	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	m = updated.(Model)
	if !m.verboseScreen.Searching() {
		t.Fatal("precondition: verboseScreen.Searching() = false after '/', want true")
	}
	return m
}

// TestModel_GlobalKeysDuringVerboseSearch_DoNotTriggerGlobalActions closes
// the bug class the picker's Editing()-bypass fix already addressed for the
// environment picker's settings-module input (see internal/ui/picker.go's
// Editing() doc comment, and PR3's apply-progress "Issues Found" entry
// which flagged this exact verbose-screen instance as a pre-existing,
// out-of-scope bug): the verbose detail pane's search input can legitimately
// contain any letter, including every root global single-letter keybinding
// (q=Quit, r=RunSelected, c=Cancel, f=RerunFailed). While the search input
// is focused, typing those letters must land in the search query, not
// trigger the corresponding global action.
func TestModel_GlobalKeysDuringVerboseSearch_DoNotTriggerGlobalActions(t *testing.T) {
	handle := newFakeRunHandle()
	runner := &fakeTestRunner{handle: handle}
	m := runningModel(t, runner)
	m = verboseScreenWithSearchActive(t, m)

	for _, r := range "qrcf" {
		updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		m = updated.(Model)
		if cmd != nil {
			if msg := cmd(); msg != nil {
				if _, ok := msg.(tea.QuitMsg); ok {
					t.Fatalf("Update(%q) while searching dispatched tea.Quit, want the key routed to the search input instead", string(r))
				}
			}
		}
	}

	if !m.verboseScreen.Searching() {
		t.Error("verboseScreen.Searching() = false after typing q/r/c/f, want still true (still searching, not quit/navigated away)")
	}
	if view := m.verboseScreen.View(); !strings.Contains(view, "qrcf") {
		t.Errorf("verboseScreen.View() = %q, want it to contain the typed query %q", view, "qrcf")
	}
	if runner.startCount() != 1 {
		t.Fatalf("runner.startCount() = %d, want 1 (only the original run -- 'r' must not have dispatched a second RunSelected)", runner.startCount())
	}
	if m.runScreen.State() == runscreen.StateCancelled {
		t.Fatal("runScreen entered StateCancelled after typing 'c' while searching, want no cancel dispatched")
	}
}

// TestModel_QuitKeyOutsideVerboseSearch_StillQuits is the guard case: when
// the verbose pane is open but NOT searching, 'q' must still behave exactly
// as before this fix (global Quit is not screen-gated by design).
func TestModel_QuitKeyOutsideVerboseSearch_StillQuits(t *testing.T) {
	handle := newFakeRunHandle()
	runner := &fakeTestRunner{handle: handle}
	m := runningModel(t, runner)
	// Drive the run to a terminal state first -- otherwise Quit's own
	// in-flight-run cancel dispatch (see model.go's Quit case) wraps
	// tea.Quit in a tea.Batch, which is irrelevant to what this guard test
	// is proving (that Quit still fires outside verbose search) and would
	// only add unrelated noise to the assertion below.
	m = runToTerminalWithMixedResults(t, m)

	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	if m.screen != ScreenVerbose {
		t.Fatalf("precondition: screen = %v, want ScreenVerbose", m.screen)
	}
	if m.verboseScreen.Searching() {
		t.Fatal("precondition: verboseScreen.Searching() = true, want false (never started a search)")
	}

	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
	_ = updated.(Model)
	if cmd == nil {
		t.Fatal("Update('q') outside verbose search returned a nil cmd, want tea.Quit")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatalf("Update('q') outside verbose search cmd() = %T, want tea.QuitMsg", cmd())
	}
}

// runToTerminalWithMixedResults drives m through a run that reaches
// StateCompleted with 1 pass and 1 fail, returning the updated Model.
func runToTerminalWithMixedResults(t *testing.T, m Model) Model {
	t.Helper()
	updated, _ := m.Update(runscreen.EventBatchMsg{Gen: m.runGen, Events: []pyshim.Event{
		{Event: pyshim.EventTestStart, ID: "app1.tests.FooTest.test_a"},
		{Event: pyshim.EventTestEnd, ID: "app1.tests.FooTest.test_a", Outcome: pyshim.OutcomePass},
		{Event: pyshim.EventTestStart, ID: "app1.tests.FooTest.test_b"},
		{Event: pyshim.EventTestEnd, ID: "app1.tests.FooTest.test_b", Outcome: pyshim.OutcomeFail},
		{Event: pyshim.EventRunEnd, Passed: 1, Failed: 1},
	}})
	m = updated.(Model)
	updated, _ = m.Update(runscreen.EventBatchMsg{Gen: m.runGen, Closed: true})
	return updated.(Model)
}

// TestModel_RerunFailedKey_BuildsFailedSetAndDispatchesNewRun covers task
// 1f.2: after a terminal state with mixed results, pressing the
// rerun-failed key issues a brand-new run (fresh generation) selecting only
// the failed subset.
func TestModel_RerunFailedKey_BuildsFailedSetAndDispatchesNewRun(t *testing.T) {
	handle := newFakeRunHandle()
	runner := &fakeTestRunner{handle: handle}
	m := runningModel(t, runner)
	m = runToTerminalWithMixedResults(t, m)
	if m.runScreen.State() != runscreen.StateCompleted {
		t.Fatalf("precondition: runScreen.State() = %v, want StateCompleted", m.runScreen.State())
	}
	firstGen := m.runGen

	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'f'}})
	m = updated.(Model)
	if cmd == nil {
		t.Fatalf("Update() on rerun-failed with a non-empty failed set returned a nil cmd, want startRunCmd")
	}
	if m.runGen == firstGen {
		t.Fatalf("runGen after rerun-failed = %d, want a fresh generation (!= %d)", m.runGen, firstGen)
	}

	msg := cmd()
	started, ok := msg.(runStartedMsg)
	if !ok {
		t.Fatalf("cmd() = %T, want runStartedMsg", msg)
	}
	if got := runner.lastSelection(); len(got) != 1 || got[0] != "app1.tests.FooTest.test_b" {
		t.Fatalf("runner.lastSelection() = %v, want only the failed test", got)
	}
	if runner.startCount() != 2 {
		t.Fatalf("runner.startCount() = %d, want 2 (initial run + rerun-failed)", runner.startCount())
	}
	_ = started
}

// TestModel_RerunFailedKey_EmptyFailedSet_NoOpWithStatusNote covers the
// "empty-failed-set edge (all green -> no-op with a status note)" scenario.
func TestModel_RerunFailedKey_EmptyFailedSet_NoOpWithStatusNote(t *testing.T) {
	handle := newFakeRunHandle()
	runner := &fakeTestRunner{handle: handle}
	m := runningModel(t, runner)

	updated, _ := m.Update(runscreen.EventBatchMsg{Gen: m.runGen, Events: []pyshim.Event{
		{Event: pyshim.EventTestStart, ID: "app1.tests"},
		{Event: pyshim.EventTestEnd, ID: "app1.tests", Outcome: pyshim.OutcomePass},
		{Event: pyshim.EventRunEnd, Passed: 1},
	}})
	m = updated.(Model)
	updated, _ = m.Update(runscreen.EventBatchMsg{Gen: m.runGen, Closed: true})
	m = updated.(Model)

	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'f'}})
	m = updated.(Model)
	if cmd != nil {
		t.Fatalf("Update() on rerun-failed with an empty failed set returned a non-nil cmd, want nil (no-op)")
	}
	if runner.startCount() != 1 {
		t.Fatalf("runner.startCount() = %d, want 1 (rerun-failed must not start a run when nothing failed)", runner.startCount())
	}

	view := m.runView()
	if !strings.Contains(view, "no failed tests to rerun") {
		t.Fatalf("runView() after a no-op rerun-failed = %q, want a status note", view)
	}
}

// TestModel_RerunFailedKey_NoOp_WhileRunInProgress proves rerun-failed is
// gated to a terminal state (task 1f.2: "keybinding on the run screen after
// a terminal state").
func TestModel_RerunFailedKey_NoOp_WhileRunInProgress(t *testing.T) {
	handle := newFakeRunHandle()
	runner := &fakeTestRunner{handle: handle}
	m := runningModel(t, runner)
	if m.runScreen.State() != runscreen.StateRunning {
		t.Fatalf("precondition: runScreen.State() = %v, want StateRunning", m.runScreen.State())
	}

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'f'}})
	if cmd != nil {
		t.Fatalf("Update() on rerun-failed while a run is in progress returned a non-nil cmd, want nil")
	}
	if runner.startCount() != 1 {
		t.Fatalf("runner.startCount() = %d, want 1 (rerun-failed must not fire mid-run)", runner.startCount())
	}
}

// TestModel_VerboseAndRerunFailedFlow is the full teatest integration flow
// for 1f: select -> run -> mixed live results -> open detail from the
// failed row -> back -> rerun-failed re-runs only that test.
func TestModel_VerboseAndRerunFailedFlow(t *testing.T) {
	handle := newFakeRunHandle()
	runner := &fakeTestRunner{handle: handle}

	tm := teatest.NewTestModel(
		t,
		NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, runner),
		teatest.WithInitialTermSize(80, 24),
	)

	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("app1/tests.py"))
	}, teatest.WithDuration(e2eWaitTimeout))

	tm.Send(tea.KeyMsg{Type: tea.KeySpace})
	tm.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})

	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("running"))
	}, teatest.WithDuration(e2eWaitTimeout))

	handle.events <- pyshim.Event{Event: pyshim.EventSuiteBuilt, Total: 2}
	handle.events <- pyshim.Event{Event: pyshim.EventTestStart, ID: "app1.tests.FooTest.test_a"}
	handle.events <- pyshim.Event{Event: pyshim.EventStdout, ID: "app1.tests.FooTest.test_a", Data: "ok output\n"}
	handle.events <- pyshim.Event{Event: pyshim.EventTestEnd, ID: "app1.tests.FooTest.test_a", Outcome: pyshim.OutcomePass}
	handle.events <- pyshim.Event{Event: pyshim.EventTestStart, ID: "app1.tests.FooTest.test_b"}
	handle.events <- pyshim.Event{
		Event: pyshim.EventTestEnd, ID: "app1.tests.FooTest.test_b",
		Outcome: pyshim.OutcomeFail, Traceback: "AssertionError: kaboom",
	}
	handle.events <- pyshim.Event{Event: pyshim.EventRunEnd, Passed: 1, Failed: 1}
	handle.closeEvents()

	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("completed:"))
	}, teatest.WithDuration(e2eWaitTimeout))

	// Move the cursor down onto the failed row (test_b), then open its
	// detail. Row 0 is the seeded placeholder for the selected module
	// ("app1.tests") itself -- selecting the whole module never resolves
	// that row's own status, since live events arrive keyed by the actual
	// method ids (see runscreen.Model.upsert's "unknown id" path) -- so
	// row 1 is test_a and row 2 is test_b.
	tm.Send(tea.KeyMsg{Type: tea.KeyDown})
	tm.Send(tea.KeyMsg{Type: tea.KeyDown})
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter})
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("AssertionError: kaboom"))
	}, teatest.WithDuration(e2eWaitTimeout))

	// Back to the Run screen, then rerun-failed. The rerun needs its own
	// fresh events channel -- the first run's handle already had its
	// channel closed to reach the terminal state above.
	rerunHandle := newFakeRunHandle()
	runner.setHandle(rerunHandle)

	tm.Send(tea.KeyMsg{Type: tea.KeyEsc})
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("completed:"))
	}, teatest.WithDuration(e2eWaitTimeout))

	tm.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'f'}})

	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("running"))
	}, teatest.WithDuration(e2eWaitTimeout))

	if got := runner.lastSelection(); len(got) != 1 || got[0] != "app1.tests.FooTest.test_b" {
		t.Fatalf("runner.lastSelection() after rerun-failed = %v, want only the failed test", got)
	}

	rerunHandle.events <- pyshim.Event{Event: pyshim.EventRunEnd, Passed: 1}
	rerunHandle.closeEvents()
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("completed:"))
	}, teatest.WithDuration(e2eWaitTimeout))

	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(e2eFinalTimeout))
}

// TestModel_FallbackSignal_TransitionsToFallbackScreen covers the wiring
// from a RunHandle's Fallback() channel to the fallback confirmation
// prompt: once waitForFallback delivers a fallbackSignalMsg for the current
// generation, the root model switches to ScreenFallback showing an active
// prompt.
func TestModel_FallbackSignal_TransitionsToFallbackScreen(t *testing.T) {
	handle := newFakeRunHandle()
	runner := &fakeTestRunner{handle: handle}
	m := runningModel(t, runner)

	updated, cmd := m.Update(fallbackSignalMsg{gen: m.runGen, signal: pyshim.FallbackSignal{Reason: pyshim.FallbackReasonZeroEvents}})
	m = updated.(Model)

	if m.screen != ScreenFallback {
		t.Fatalf("screen after fallbackSignalMsg = %v, want ScreenFallback", m.screen)
	}
	if !m.fallbackScreen.Active() || m.fallbackScreen.Phase() != fallback.PhasePrompt {
		t.Fatalf("fallbackScreen after fallbackSignalMsg: active=%v phase=%v, want active in PhasePrompt", m.fallbackScreen.Active(), m.fallbackScreen.Phase())
	}
	if cmd != nil {
		t.Fatalf("Update(fallbackSignalMsg) returned a non-nil cmd, want nil (no further I/O until the user decides)")
	}
}

// TestModel_FallbackSignal_StaleGen_Ignored proves a fallback signal from a
// superseded/cancelled run's generation is dropped, mirroring
// runscreen.EventBatchMsg's own Gen guard.
func TestModel_FallbackSignal_StaleGen_Ignored(t *testing.T) {
	handle := newFakeRunHandle()
	runner := &fakeTestRunner{handle: handle}
	m := runningModel(t, runner)
	staleGen := m.runGen - 1

	updated, _ := m.Update(fallbackSignalMsg{gen: staleGen, signal: pyshim.FallbackSignal{Reason: pyshim.FallbackReasonZeroEvents}})
	m = updated.(Model)

	if m.screen == ScreenFallback || m.fallbackScreen.Active() {
		t.Fatalf("a stale-gen fallbackSignalMsg activated the fallback screen, want it dropped")
	}
}

// fallbackTriggeredModel drives m (already running) through a
// fallbackSignalMsg, returning the resulting Model on ScreenFallback with
// an active PhasePrompt fallbackScreen.
func fallbackTriggeredModel(t *testing.T, m Model, reason pyshim.FallbackReason) Model {
	t.Helper()
	updated, _ := m.Update(fallbackSignalMsg{gen: m.runGen, signal: pyshim.FallbackSignal{Reason: reason}})
	return updated.(Model)
}

// TestModel_FallbackConfirm_DiscardsLiveResultsAndDispatchesFallbackRun
// covers the design's "on trigger (c), discard the live results" and the
// confirm path in general: confirming resets the run screen (discarding
// whatever was displayed) and issues the degraded re-run through
// TestRunner.StartFallback with the selection the original run used.
func TestModel_FallbackConfirm_DiscardsLiveResultsAndDispatchesFallbackRun(t *testing.T) {
	handle := newFakeRunHandle()
	runner := &fakeTestRunner{handle: handle}
	runner.setFallbackHandle(newFakeFallbackHandle(textparse.Summary{Total: 1, Passed: 1, OK: true}, nil))

	m := readyModel(runner)
	m, _ = pressRune(m, ' ') // select the whole app1.tests module
	m, cmd0 := pressRune(m, 'r')
	started := cmd0().(runStartedMsg)
	updated0, _ := m.Update(started)
	m = updated0.(Model)
	m = runToTerminalWithMixedResults(t, m)
	if len(m.runScreen.Rows()) == 0 {
		t.Fatalf("precondition: runScreen has no rows to discard")
	}

	m = fallbackTriggeredModel(t, m, pyshim.FallbackReasonMalformedThreshold)

	updated, cmd := m.Update(fallback.ConfirmedMsg{})
	m = updated.(Model)

	if len(m.runScreen.Rows()) != 0 {
		t.Fatalf("runScreen.Rows() after confirm = %+v, want discarded (empty)", m.runScreen.Rows())
	}
	if m.fallbackScreen.Phase() != fallback.PhaseRunning {
		t.Fatalf("fallbackScreen.Phase() after confirm = %v, want PhaseRunning", m.fallbackScreen.Phase())
	}
	if cmd == nil {
		t.Fatalf("Update(fallback.ConfirmedMsg{}) returned a nil cmd, want startFallbackRunCmd")
	}

	// startFallbackRunCmd returns as soon as the degraded re-run has
	// started (mirrors runStartedMsg's own start-then-wait split) so the
	// root Model can retain the live FallbackHandle -- see
	// TestModel_QuitDuringFallbackRunning_CancelsFallbackHandle.
	msg := cmd()
	fbStarted, ok := msg.(fallbackStartedMsg)
	if !ok {
		t.Fatalf("cmd() = %T, want fallbackStartedMsg", msg)
	}
	updated, waitCmd := m.Update(fbStarted)
	m = updated.(Model)
	if waitCmd == nil {
		t.Fatalf("Update(fallbackStartedMsg) returned a nil cmd, want waitForFallbackResult")
	}

	msg = waitCmd()
	result, ok := msg.(fallbackResultMsg)
	if !ok {
		t.Fatalf("cmd() = %T, want fallbackResultMsg", msg)
	}
	if result.err != nil || result.summary.Total != 1 {
		t.Fatalf("fallbackResultMsg = %+v, want the fake fallback handle's result", result)
	}
	if runner.fallbackStartCount() != 1 {
		t.Fatalf("runner.fallbackStartCount() = %d, want 1", runner.fallbackStartCount())
	}
	if got := runner.lastFallbackSelection(); len(got) != 1 || got[0] != "app1.tests" {
		t.Fatalf("runner.lastFallbackSelection() = %v, want the original run's selection [app1.tests]", got)
	}
}

// TestModel_FallbackDecline_ReturnsToRunScreen covers "decline -> stay on
// the failed/incomplete summary": declining must not touch the run screen
// and must return navigation to it.
func TestModel_FallbackDecline_ReturnsToRunScreen(t *testing.T) {
	handle := newFakeRunHandle()
	runner := &fakeTestRunner{handle: handle}
	m := runningModel(t, runner)
	m = runToTerminalWithMixedResults(t, m)
	rowsBefore := m.runScreen.Rows()

	m = fallbackTriggeredModel(t, m, pyshim.FallbackReasonZeroEvents)

	updated, cmd := m.Update(fallback.DeclinedMsg{})
	m = updated.(Model)

	if m.screen != ScreenRun {
		t.Fatalf("screen after decline = %v, want ScreenRun", m.screen)
	}
	if m.fallbackScreen.Active() {
		t.Fatalf("fallbackScreen still active after decline, want reset")
	}
	if len(m.runScreen.Rows()) != len(rowsBefore) {
		t.Fatalf("runScreen.Rows() changed after decline = %+v, want unchanged %+v", m.runScreen.Rows(), rowsBefore)
	}
	if runner.fallbackStartCount() != 0 {
		t.Fatalf("runner.fallbackStartCount() = %d, want 0 (decline must never start a fallback run)", runner.fallbackStartCount())
	}
	if cmd != nil {
		t.Fatalf("Update(fallback.DeclinedMsg{}) returned a non-nil cmd, want nil")
	}
}

// TestModel_FallbackResult_ShowsSummary_ThenBackReturnsToRunScreen covers
// the terminal leg of the flow: once fallbackResultMsg lands, the fallback
// screen shows PhaseSummary, and Esc (the Back key) is the escape hatch
// back to the Run screen once (and only once) a summary is showing.
func TestModel_FallbackResult_ShowsSummary_ThenBackReturnsToRunScreen(t *testing.T) {
	handle := newFakeRunHandle()
	runner := &fakeTestRunner{handle: handle}
	runner.setFallbackHandle(newFakeFallbackHandle(textparse.Summary{Total: 2, Passed: 1, Failed: 1}, nil))

	m := runningModel(t, runner)
	m = fallbackTriggeredModel(t, m, pyshim.FallbackReasonStartupTimeout)
	updated, _ := m.Update(fallback.ConfirmedMsg{})
	m = updated.(Model)

	updated, _ = m.Update(fallbackResultMsg{gen: m.runGen, summary: textparse.Summary{Total: 2, Passed: 1, Failed: 1}})
	m = updated.(Model)

	if m.fallbackScreen.Phase() != fallback.PhaseSummary {
		t.Fatalf("fallbackScreen.Phase() after result = %v, want PhaseSummary", m.fallbackScreen.Phase())
	}
	view := m.View()
	if !strings.Contains(view, "total: 2") {
		t.Fatalf("View() after fallback result = %q, want the parsed summary counts", view)
	}

	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = updated.(Model)
	if m.screen != ScreenRun {
		t.Fatalf("screen after esc on a fallback summary = %v, want ScreenRun", m.screen)
	}
}

// TestModel_FallbackResult_StaleGen_Ignored mirrors the runscreen Gen guard
// for the fallback result path too.
func TestModel_FallbackResult_StaleGen_Ignored(t *testing.T) {
	handle := newFakeRunHandle()
	runner := &fakeTestRunner{handle: handle}
	m := runningModel(t, runner)
	m = fallbackTriggeredModel(t, m, pyshim.FallbackReasonZeroEvents)
	updated, _ := m.Update(fallback.ConfirmedMsg{})
	m = updated.(Model)
	staleGen := m.runGen - 1

	updated, _ = m.Update(fallbackResultMsg{gen: staleGen, summary: textparse.Summary{Total: 99}})
	m = updated.(Model)

	if m.fallbackScreen.Phase() != fallback.PhaseRunning {
		t.Fatalf("fallbackScreen.Phase() after a stale-gen result = %v, want still PhaseRunning (result dropped)", m.fallbackScreen.Phase())
	}
}

// TestModel_QuitDuringFallbackRunning_CancelsFallbackHandle closes the
// orphaned-process gap flagged by sdd-verify (obs #76 WARNING): quitting
// while a confirmed fallback re-run is still in fallback.PhaseRunning must
// dispatch Cancel() on the live FallbackHandle alongside tea.Quit, mirroring
// how the 'c' keybinding dispatches RunHandle.Cancel() for the primary run
// (see TestModel_CancelKey_DispatchesCancelAndMarksRequested) -- otherwise
// the spawned degraded-mode subprocess is orphaned with zero cleanup.
func TestModel_QuitDuringFallbackRunning_CancelsFallbackHandle(t *testing.T) {
	handle := newFakeRunHandle()
	runner := &fakeTestRunner{handle: handle}
	fbHandle := newRunningFakeFallbackHandle()
	runner.setFallbackHandle(fbHandle)

	m := runningModel(t, runner)
	m = fallbackTriggeredModel(t, m, pyshim.FallbackReasonZeroEvents)

	updated, cmd := m.Update(fallback.ConfirmedMsg{})
	m = updated.(Model)
	if cmd == nil {
		t.Fatalf("Update(fallback.ConfirmedMsg{}) returned a nil cmd, want startFallbackRunCmd")
	}
	started, ok := cmd().(fallbackStartedMsg)
	if !ok {
		t.Fatalf("cmd() = %T, want fallbackStartedMsg", started)
	}
	updated, _ = m.Update(started)
	m = updated.(Model)

	if m.fallbackScreen.Phase() != fallback.PhaseRunning {
		t.Fatalf("fallbackScreen.Phase() = %v, want PhaseRunning", m.fallbackScreen.Phase())
	}

	_, quitCmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if quitCmd == nil {
		t.Fatalf("Update() on ctrl+c during PhaseRunning returned a nil cmd, want a cancel+quit batch")
	}

	batch, ok := quitCmd().(tea.BatchMsg)
	if !ok {
		t.Fatalf("quitCmd() = %T, want tea.BatchMsg (cancel dispatch + tea.Quit)", batch)
	}
	var sawQuit bool
	for _, sub := range batch {
		if _, ok := sub().(tea.QuitMsg); ok {
			sawQuit = true
		}
	}
	if !sawQuit {
		t.Fatalf("quit batch did not include tea.QuitMsg")
	}

	if fbHandle.cancelCount() != 1 {
		t.Fatalf("fbHandle.cancelCount() = %d, want 1 (quitting during PhaseRunning must cancel the live fallback handle)", fbHandle.cancelCount())
	}
}

// TestModel_QuitOutsideFallbackRunning_DoesNotTouchFallbackHandle proves the
// new quit-time cancel dispatch is scoped to an active PhaseRunning fallback
// run only -- quitting with no fallback flow in progress must still be the
// plain, single tea.Quit cmd (matching TestModelUpdateQuit's expectations)
// and must never call Cancel() on a handle from a completed fallback run.
func TestModel_QuitOutsideFallbackRunning_DoesNotTouchFallbackHandle(t *testing.T) {
	handle := newFakeRunHandle()
	runner := &fakeTestRunner{handle: handle}
	fbHandle := newFakeFallbackHandle(textparse.Summary{Total: 1, Passed: 1, OK: true}, nil)
	runner.setFallbackHandle(fbHandle)

	m := runningModel(t, runner)
	m = fallbackTriggeredModel(t, m, pyshim.FallbackReasonZeroEvents)
	updated, cmd := m.Update(fallback.ConfirmedMsg{})
	m = updated.(Model)
	started := cmd().(fallbackStartedMsg)
	updated, waitCmd := m.Update(started)
	m = updated.(Model)
	resultMsg := waitCmd()
	updated, _ = m.Update(resultMsg)
	m = updated.(Model)

	if m.fallbackScreen.Phase() != fallback.PhaseSummary {
		t.Fatalf("precondition: fallbackScreen.Phase() = %v, want PhaseSummary", m.fallbackScreen.Phase())
	}

	_, quitCmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if quitCmd == nil {
		t.Fatalf("Update() on ctrl+c returned a nil cmd, want tea.Quit")
	}
	if _, ok := quitCmd().(tea.QuitMsg); !ok {
		t.Fatalf("quitCmd() = %T, want tea.QuitMsg directly (no fallback run in flight)", quitCmd())
	}
	if fbHandle.cancelCount() != 0 {
		t.Fatalf("fbHandle.cancelCount() = %d, want 0 (fallback run already reached PhaseSummary, nothing to cancel)", fbHandle.cancelCount())
	}
}

// TestModel_QuitDuringPrimaryRunning_CancelsRunHandle closes the orphaned
// -process gap on the primary run path (symmetric to
// TestModel_QuitDuringFallbackRunning_CancelsFallbackHandle, which closed
// the analogous gap on the fallback path): quitting while the primary run
// screen is still in runscreen.StateRunning must dispatch Cancel() on the
// live RunHandle alongside tea.Quit, mirroring how the 'c' keybinding
// dispatches it (see TestModel_CancelKey_DispatchesCancelAndMarksRequested)
// -- otherwise, on platforms without an OS-level kill-on-parent-exit
// mechanism (Linux), the spawned "manage.py test" subprocess is orphaned
// with zero cleanup. Covers both quit keybindings (ctrl+c and q).
func TestModel_QuitDuringPrimaryRunning_CancelsRunHandle(t *testing.T) {
	tests := []struct {
		name string
		msg  tea.KeyMsg
	}{
		{name: "ctrl+c cancels and quits", msg: tea.KeyMsg{Type: tea.KeyCtrlC}},
		{name: "q cancels and quits", msg: tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handle := newFakeRunHandle()
			runner := &fakeTestRunner{handle: handle}
			m := runningModel(t, runner)

			_, quitCmd := m.Update(tt.msg)
			if quitCmd == nil {
				t.Fatalf("Update() during an active primary run returned a nil cmd, want a cancel+quit batch")
			}

			batch, ok := quitCmd().(tea.BatchMsg)
			if !ok {
				t.Fatalf("quitCmd() = %T, want tea.BatchMsg (cancel dispatch + tea.Quit)", quitCmd())
			}
			var sawQuit bool
			for _, sub := range batch {
				if _, ok := sub().(tea.QuitMsg); ok {
					sawQuit = true
				}
			}
			if !sawQuit {
				t.Fatalf("quit batch did not include tea.QuitMsg")
			}

			if handle.cancelCount() != 1 {
				t.Fatalf("handle.cancelCount() = %d, want 1 (quitting during an active run must cancel the live RunHandle)", handle.cancelCount())
			}
		})
	}
}

// TestModel_QuitOutsidePrimaryRunning_DoesNotTouchRunHandle proves the new
// quit-time cancel dispatch is scoped to an active (StateRunning) primary
// run only -- quitting with no run ever started must still be the plain,
// single tea.Quit cmd (matching TestModelUpdateQuit's expectations) and
// must never call Cancel() on a handle.
func TestModel_QuitOutsidePrimaryRunning_DoesNotTouchRunHandle(t *testing.T) {
	handle := newFakeRunHandle()
	runner := &fakeTestRunner{handle: handle}
	m := readyModel(runner) // no run started yet -- m.runHandle is nil

	_, quitCmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if quitCmd == nil {
		t.Fatalf("Update() on ctrl+c returned a nil cmd, want tea.Quit")
	}
	if _, ok := quitCmd().(tea.QuitMsg); !ok {
		t.Fatalf("quitCmd() = %T, want tea.QuitMsg directly (no run in flight)", quitCmd())
	}
	if handle.cancelCount() != 0 {
		t.Fatalf("handle.cancelCount() = %d, want 0 (no run active, nothing to cancel)", handle.cancelCount())
	}
}

// TestModel_QuitAfterPrimaryRunCompleted_DoesNotTouchRunHandle proves the
// quit-time cancel dispatch does not fire once the run has already reached
// a terminal state -- there is nothing left to cancel, and re-cancelling a
// finished handle would be pointless (though harmless, since Cancel() is
// idempotent on the runner side).
func TestModel_QuitAfterPrimaryRunCompleted_DoesNotTouchRunHandle(t *testing.T) {
	handle := newFakeRunHandle()
	runner := &fakeTestRunner{handle: handle}
	m := runningModel(t, runner)

	updated, _ := m.Update(runscreen.EventBatchMsg{Gen: m.runGen, Closed: true})
	m = updated.(Model)
	if m.runScreen.State() == runscreen.StateRunning {
		t.Fatalf("precondition: runScreen.State() is still StateRunning after a closed channel event")
	}

	_, quitCmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if quitCmd == nil {
		t.Fatalf("Update() on ctrl+c returned a nil cmd, want tea.Quit")
	}
	if _, ok := quitCmd().(tea.QuitMsg); !ok {
		t.Fatalf("quitCmd() = %T, want tea.QuitMsg directly (run already completed)", quitCmd())
	}
	if handle.cancelCount() != 0 {
		t.Fatalf("handle.cancelCount() = %d, want 0 (run already completed, nothing to cancel)", handle.cancelCount())
	}
}
