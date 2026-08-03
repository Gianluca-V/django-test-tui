package ui

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/pyshim"
	"github.com/gianluca-v/django-test-tui/internal/ui/runscreen"
)

// fakeSetupReporterRunHandle wraps fakeRunHandle and additionally
// implements the locally-declared SetupReporter interface (mirroring
// *orchestration.Run) -- proving the root model's SetupReporter check
// works via plain structural typing, with no internal/orchestration import
// required (design: "Setup-failure surfacing without touching
// ui.RunHandle").
type fakeSetupReporterRunHandle struct {
	*fakeRunHandle
	setupErr error
}

func (f *fakeSetupReporterRunHandle) SetupError() error { return f.setupErr }

// TestModel_RunCompletesWithSetupError_ShowsSetupFailedNote covers task
// 5.3's "render SetupReporter label on failure": once a run backed by a
// SetupReporter-implementing handle reaches a terminal state with a
// non-nil SetupError, the run screen must surface a "setup failed: ..."
// note (design: "the run screen does if sr,ok:=handle.(SetupReporter);
// ok && sr.SetupError()!=nil {...label...}").
func TestModel_RunCompletesWithSetupError_ShowsSetupFailedNote(t *testing.T) {
	wantErr := errors.New("migrate: exit status 1")
	handle := &fakeSetupReporterRunHandle{fakeRunHandle: newFakeRunHandle(), setupErr: wantErr}
	runner := &fakeTestRunner{handle: handle}

	m := runningModel(t, runner)

	updated, _ := m.Update(runscreen.EventBatchMsg{
		Gen:    m.runGen,
		Events: nil,
		Closed: true,
	})
	m = updated.(Model)

	if !strings.Contains(m.runNote, "setup failed") {
		t.Fatalf("runNote = %q, want it to contain %q", m.runNote, "setup failed")
	}
	if !strings.Contains(m.runNote, wantErr.Error()) {
		t.Fatalf("runNote = %q, want it to contain the underlying error %q", m.runNote, wantErr.Error())
	}
}

// fakeStderrRunHandle wraps fakeRunHandle and implements StderrSnapshotter
// (mirroring *runner.Run) so the incomplete-run stderr surfacing can be
// tested with no real subprocess.
type fakeStderrRunHandle struct {
	*fakeRunHandle
	stderr []byte
}

func (f *fakeStderrRunHandle) StderrSnapshot() []byte { return f.stderr }

// TestModel_IncompleteRun_ShowsCapturedStderr proves that when a run ends
// incomplete (the process died before run_end), the run view surfaces the
// captured stderr tail -- the traceback the user needs to diagnose the
// crash -- instead of only the bare "incomplete run" message.
func TestModel_IncompleteRun_ShowsCapturedStderr(t *testing.T) {
	traceback := "Traceback (most recent call last):\n  django.db.utils.OperationalError: could not connect to server"
	handle := &fakeStderrRunHandle{fakeRunHandle: newFakeRunHandle(), stderr: []byte(traceback + "\n")}
	runner := &fakeTestRunner{handle: handle}

	m := runningModel(t, runner)

	// Channel closes with no run_end and no cancel -> StateIncomplete.
	updated, _ := m.Update(runscreen.EventBatchMsg{Gen: m.runGen, Closed: true})
	m = updated.(Model)

	if m.runScreen.State() != runscreen.StateIncomplete {
		t.Fatalf("precondition: runScreen.State() = %v, want StateIncomplete", m.runScreen.State())
	}
	view := m.runView()
	if !strings.Contains(view, "OperationalError: could not connect to server") {
		t.Errorf("run view did not surface the captured stderr traceback; got:\n%s", view)
	}
}

// TestModel_CopyKey_YanksIncompleteRunStderr proves the Copy key ('y')
// selects the incomplete run's captured stderr as the clipboard content and
// confirms with a transient note -- so the user copies just the traceback,
// not the whole terminal.
func TestModel_CopyKey_YanksIncompleteRunStderr(t *testing.T) {
	traceback := "django.db.utils.OperationalError: permission denied to create database"
	handle := &fakeStderrRunHandle{fakeRunHandle: newFakeRunHandle(), stderr: []byte(traceback + "\n")}
	runner := &fakeTestRunner{handle: handle}

	m := runningModel(t, runner)
	updated, _ := m.Update(runscreen.EventBatchMsg{Gen: m.runGen, Closed: true})
	m = updated.(Model)
	if m.copyableContent() != traceback {
		t.Fatalf("copyableContent() = %q, want the captured stderr %q", m.copyableContent(), traceback)
	}

	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("Copy key produced no command (expected the OSC52 clipboard write)")
	}
	if !strings.Contains(m.copyNote, "copied") {
		t.Errorf("copyNote = %q, want a copied-confirmation", m.copyNote)
	}

	// The confirmation is transient: the next keypress clears it.
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	m = updated.(Model)
	if m.copyNote != "" {
		t.Errorf("copyNote = %q after a subsequent key, want it cleared", m.copyNote)
	}
}

// TestModel_RunCompletesWithoutSetupReporter_NoNote is the non-regression
// companion: every existing fake/plain RunHandle (the overwhelming
// majority -- no environment providers configured) does not implement
// SetupReporter, so no note is ever added on a normal completion.
func TestModel_RunCompletesWithoutSetupReporter_NoNote(t *testing.T) {
	handle := newFakeRunHandle()
	runner := &fakeTestRunner{handle: handle}

	m := runningModel(t, runner)

	updated, _ := m.Update(runscreen.EventBatchMsg{
		Gen:    m.runGen,
		Events: []pyshim.Event{{Event: pyshim.EventRunEnd, Passed: 1}},
		Closed: true,
	})
	m = updated.(Model)

	if m.runNote != "" {
		t.Fatalf("runNote = %q, want empty (no SetupReporter, no setup failure)", m.runNote)
	}
}

// TestModel_SetupErrorAfterCancel_IsNotSurfaced proves a user-requested
// cancel does not get reported back as a failure. Killing the run mid-setup
// makes `docker compose up` exit non-zero, so the pipeline records a
// SetupError like "docker compose up failed: exit status 1" -- but the user
// caused that on purpose. Showing it turns a successful cancel into what
// looks like a Docker crash.
func TestModel_SetupErrorAfterCancel_IsNotSurfaced(t *testing.T) {
	handle := &fakeSetupReporterRunHandle{
		fakeRunHandle: newFakeRunHandle(),
		setupErr:      errors.New("orchestration: docker compose up failed: exit status 1"),
	}
	m := runningModel(t, &fakeTestRunner{handle: handle})

	// The user cancels, then the pipeline collapses and closes the channel.
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'c'}})
	m = updated.(Model)
	updated, _ = m.Update(runscreen.EventBatchMsg{Gen: m.runGen, Closed: true})
	m = updated.(Model)

	if m.runScreen.State() != runscreen.StateCancelled {
		t.Fatalf("precondition: State() = %v, want StateCancelled", m.runScreen.State())
	}
	if strings.Contains(m.runNote, "setup failed") {
		t.Errorf("runNote = %q, want no setup-failure note on a user-requested cancel", m.runNote)
	}
	if strings.Contains(m.runView(), "exit status 1") {
		t.Errorf("run view leaks the cancel-induced docker exit status; got:\n%s", m.runView())
	}
}
