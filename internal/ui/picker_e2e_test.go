package ui

import (
	"bytes"
	"reflect"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/exp/teatest"

	"github.com/gianluca-v/django-test-tui/internal/environment"
	"github.com/gianluca-v/django-test-tui/internal/pyshim"
)

// TestPickerFlowE2E_DetectSelectConfirmThenRunPersistsEnvProfile is the
// full teatest integration flow for the environment picker (spec:
// environment-manager, thin slice): detect two interpreters -> select the
// non-default one -> type a DJANGO_SETTINGS_MODULE -> confirm -> trigger a
// run on the Discovery screen -> the confirmed profile reaches
// TestRunner.Start AND is what gets persisted in the completed run's
// history record -- all driven through a real tea.Program via a fake
// environment.Resolver/TestRunner/persistence.Store (no real subprocess,
// no real filesystem/PATH lookups).
func TestPickerFlowE2E_DetectSelectConfirmThenRunPersistsEnvProfile(t *testing.T) {
	handle := newFakeRunHandle()
	runner := &fakeTestRunner{handle: handle}
	store := &fakeStore{saveID: 1}

	venv := environment.Interpreter{Path: "/proj/.venv/bin/python", Source: "venv"}
	system := environment.Interpreter{Path: "/usr/bin/python3", Source: "system (python3)"}
	resolver := fakeEnvResolver{interps: []environment.Interpreter{venv, system}}

	model := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, runner).
		WithEnvironment(resolver).
		WithStore(store)

	tm := teatest.NewTestModel(t, model, teatest.WithInitialTermSize(100, 30))

	// Discovery loads first (tab 1 starting point).
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("app1/tests.py"))
	}, teatest.WithDuration(e2eWaitTimeout))

	// Move to the Environment screen -- both detected interpreters must be
	// listed (spec: "Multiple interpreters found... both are listed and
	// one is selectable").
	tm.Send(tea.KeyMsg{Type: tea.KeyTab})
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("venv")) && bytes.Contains(bts, []byte("system (python3)"))
	}, teatest.WithDuration(e2eWaitTimeout))

	// Select the second (non-default) interpreter.
	tm.Send(tea.KeyMsg{Type: tea.KeyDown})
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter})
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("system (python3)")) && bytes.Contains(bts, []byte("DJANGO_SETTINGS_MODULE"))
	}, teatest.WithDuration(e2eWaitTimeout))

	// Type a settings module deliberately containing letters that collide
	// with global single-letter keybindings (q/r/c/f) -- proving the real
	// tea.Program routes them to the picker's text input rather than
	// quitting/running/cancelling/rerunning.
	for _, r := range "config.settings_qa" {
		tm.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter})
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("environment confirmed")) && bytes.Contains(bts, []byte("config.settings_qa"))
	}, teatest.WithDuration(e2eWaitTimeout))

	// Back to Discovery (one shift+tab: Environment -> Discovery).
	tm.Send(tea.KeyMsg{Type: tea.KeyShiftTab})
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("app1/tests.py"))
	}, teatest.WithDuration(e2eWaitTimeout))

	// Select everything and run -- the confirmed profile must reach
	// TestRunner.Start.
	tm.Send(tea.KeyMsg{Type: tea.KeySpace})
	tm.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("running"))
	}, teatest.WithDuration(e2eWaitTimeout))

	if got := runner.lastProfile(); got.SettingsModule != "config.settings_qa" || !reflect.DeepEqual(got.Interpreter, system) {
		t.Fatalf("runner.lastProfile() = %+v, want {Interpreter: %+v, SettingsModule: %q}", got, system, "config.settings_qa")
	}

	// Complete the run -- persistence must record the confirmed profile's
	// label.
	handle.events <- pyshim.Event{Event: pyshim.EventTestStart, ID: "app1.tests.FooTest.test_a"}
	handle.events <- pyshim.Event{Event: pyshim.EventTestEnd, ID: "app1.tests.FooTest.test_a", Outcome: pyshim.OutcomePass}
	handle.events <- pyshim.Event{Event: pyshim.EventRunEnd, Passed: 1}
	handle.closeEvents()

	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("completed:"))
	}, teatest.WithDuration(e2eWaitTimeout))

	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(e2eFinalTimeout))

	saved := store.savedRuns()
	if len(saved) != 1 {
		t.Fatalf("store.savedRuns() len = %d, want 1", len(saved))
	}
	if want := "system (python3) | config.settings_qa"; saved[0].EnvProfile != want {
		t.Errorf("saved RunRecord.EnvProfile = %q, want %q", saved[0].EnvProfile, want)
	}
}
