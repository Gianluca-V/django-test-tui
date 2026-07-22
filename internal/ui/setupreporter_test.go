package ui

import (
	"errors"
	"strings"
	"testing"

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
