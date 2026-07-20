package ui

import (
	"bytes"
	"errors"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/exp/teatest"

	"github.com/gianluca-v/django-test-tui/internal/discovery"
	"github.com/gianluca-v/django-test-tui/internal/pyshim"
)

// fakeCoexistenceDiscoverer is a stateful test double proving the full
// coexistence flow at the ui-level boundary: internal/ui never sees
// engine.Engine directly (design: "UI depends on interfaces, not
// concretes"), so "discovery uses the picked engine" is proven here the
// same way cmd/runner's real projectDiscoverer would behave -- Discover()
// only succeeds, and returns the pytest-shaped tree, once the shared
// fakeEngineSelector has actually recorded "pytest" (mirrors
// cmd/runner.engineHolder.get() erroring before a coexistence pick lands).
type fakeCoexistenceDiscoverer struct {
	selector *fakeEngineSelector
}

func (f fakeCoexistenceDiscoverer) Discover() (discovery.Tree, error) {
	if f.selector.selected != "pytest" {
		return discovery.Tree{}, errors.New("engine not yet selected")
	}
	return pytestDiscoveredTree(), nil
}

// pytestDiscoveredTree seeds TWO sibling bare functions under one module
// (not one) -- selecting only test_bare must leave the module Partial
// (rather than fully Selected), so SelectedLabels() reports the leaf's own
// id, proving the run request threads the actual pytest node id through,
// not a collapsed parent id.
func pytestDiscoveredTree() discovery.Tree {
	return discovery.Tree{
		Engine: discovery.EnginePytest,
		Roots: []discovery.Node{
			{
				ID: "test_sample.py", Label: "test_sample.py", Kind: discovery.KindModule,
				Children: []discovery.Node{
					{ID: "test_sample.py::test_bare", Label: "test_bare", Kind: discovery.KindFunction},
					{ID: "test_sample.py::test_other", Label: "test_other", Kind: discovery.KindFunction},
				},
			},
		},
	}
}

// TestEnginePickerFlowE2E_CoexistenceThenPickPytest_DiscoveryUsesPytest is
// the full teatest integration flow for the engine picker (spec:
// engine-selection, "Coexistence prompt"; task 4.5: "full pure-pytest
// project discover->run->verbose flow"): a genuine coexistence is
// signalled via WithEngineChoices -> the picker screen shows first, BEFORE
// any discovery output -> the user picks pytest -> the confirmed choice
// reaches EngineSelector.SelectEngine -> discovery then runs and renders
// the pytest-shaped tree (bare function, no Django dotted-id class/method
// nesting) -> the bare function is selected and run -> live results render
// -> its detail opens in the verbose screen -- all driven through a real
// tea.Program.
func TestEnginePickerFlowE2E_CoexistenceThenPickPytest_DiscoveryUsesPytest(t *testing.T) {
	selector := &fakeEngineSelector{}
	discoverer := fakeCoexistenceDiscoverer{selector: selector}
	handle := newFakeRunHandle()
	runner := &fakeTestRunner{handle: handle}

	model := NewModel(discoverer, runner).
		WithEngineChoices([]string{"django", "pytest"}, selector)

	tm := teatest.NewTestModel(t, model, teatest.WithInitialTermSize(100, 30))

	// The picker shows first -- discovery is withheld until a choice is
	// confirmed (see TestModel_WithEngineChoices_ShowsEnginePickerBeforeDiscovery
	// for the unit-level proof that Init() never dispatches discoverCmd
	// while this screen is showing).
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("Both Django and pytest were detected"))
	}, teatest.WithDuration(e2eWaitTimeout))

	// Move down to "pytest" and confirm.
	tm.Send(tea.KeyMsg{Type: tea.KeyDown})
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter})

	// Discovery now runs through the SAME fake Discoverer, which only
	// succeeds once SelectEngine("pytest") landed -- the rendered tree
	// proves the picked engine actually drove discovery, not just that
	// SOME discovery happened.
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("test_bare"))
	}, teatest.WithDuration(e2eWaitTimeout))

	if selector.selected != "pytest" {
		t.Fatalf("selector.selected = %q, want %q", selector.selected, "pytest")
	}

	// Select the pytest bare-function leaf and run it -- proves the
	// selection -> run request path works unchanged for a pytest-shaped
	// (function, not class/method) tree. Row 0 is the module
	// ("test_sample.py") itself; row 1 is the bare test_bare function.
	tm.Send(tea.KeyMsg{Type: tea.KeyDown})
	tm.Send(tea.KeyMsg{Type: tea.KeySpace})
	tm.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("running"))
	}, teatest.WithDuration(e2eWaitTimeout))

	if got := runner.lastSelection(); len(got) != 1 || got[0] != "test_sample.py::test_bare" {
		t.Fatalf("runner.lastSelection() = %v, want the pytest node id [%q]", got, "test_sample.py::test_bare")
	}

	handle.events <- pyshim.Event{Event: pyshim.EventSuiteBuilt, Total: 1}
	handle.events <- pyshim.Event{Event: pyshim.EventTestStart, ID: "test_sample.py::test_bare"}
	handle.events <- pyshim.Event{Event: pyshim.EventStdout, ID: "test_sample.py::test_bare", Data: "pytest ran\n"}
	handle.events <- pyshim.Event{Event: pyshim.EventTestEnd, ID: "test_sample.py::test_bare", Outcome: pyshim.OutcomePass}
	handle.events <- pyshim.Event{Event: pyshim.EventRunEnd, Passed: 1}
	handle.closeEvents()

	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("completed:"))
	}, teatest.WithDuration(e2eWaitTimeout))

	// Open the just-completed pytest test's captured detail in the verbose
	// screen.
	tm.Send(tea.KeyMsg{Type: tea.KeyDown})
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter})
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("pytest ran"))
	}, teatest.WithDuration(e2eWaitTimeout))

	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(e2eFinalTimeout))
}

// TestEnginePickerFlowE2E_NoCoexistence_DiscoveryRunsImmediately is the
// non-regression companion: without WithEngineChoices, discovery runs
// immediately and the picker is never shown, exactly like every pre-PR4
// single-engine project.
func TestEnginePickerFlowE2E_NoCoexistence_DiscoveryRunsImmediately(t *testing.T) {
	model := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{})

	tm := teatest.NewTestModel(t, model, teatest.WithInitialTermSize(100, 30))

	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("app1/tests.py"))
	}, teatest.WithDuration(e2eWaitTimeout))

	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(e2eFinalTimeout))
}
