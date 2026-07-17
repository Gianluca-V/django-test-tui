package runner

import (
	"errors"
	"testing"
)

// fakeProcessHandle, fakeJobHandle, and fakeThreadHandle let the
// suspend->assign->resume choreography (JD-3) be exercised with zero real
// OS calls: they record every call made against them so tests can assert
// both the outcome and the exact call sequence.
type fakeProcessHandle struct {
	closed bool
}

func (f *fakeProcessHandle) Close() error {
	f.closed = true
	return nil
}

type fakeJobHandle struct {
	assignErr   error
	assignedTo  processHandle
	assignCalls int
	closed      bool
}

func (f *fakeJobHandle) Assign(ph processHandle) error {
	f.assignCalls++
	f.assignedTo = ph
	return f.assignErr
}

func (f *fakeJobHandle) Close() error {
	f.closed = true
	return nil
}

type fakeThreadHandle struct {
	resumeErr   error
	resumeCalls int
	closeCalls  int
	// order records the relative call sequence ("resume", "close") for
	// this handle specifically, so tests can assert Close always follows
	// Resume and never the reverse.
	order *[]string
}

func (f *fakeThreadHandle) Resume() error {
	f.resumeCalls++
	if f.order != nil {
		*f.order = append(*f.order, "thread.resume")
	}
	return f.resumeErr
}

func (f *fakeThreadHandle) Close() error {
	f.closeCalls++
	if f.order != nil {
		*f.order = append(*f.order, "thread.close")
	}
	return nil
}

func TestAssignAndResume_HappyPath_AssignsBeforeResumeAndClosesThreadAfter(t *testing.T) {
	var order []string
	ph := &fakeProcessHandle{}
	jh := &fakeJobHandle{}
	th := &fakeThreadHandle{order: &order}

	// Wrap jh.Assign to also record ordering relative to the thread calls.
	origAssign := jh.assignErr
	_ = origAssign
	assignRecorder := func(p processHandle) error {
		order = append(order, "job.assign")
		return jh.Assign(p)
	}
	jhRecording := &recordingJobHandle{assign: assignRecorder, jh: jh}

	if err := assignAndResume(ph, jhRecording, th); err != nil {
		t.Fatalf("assignAndResume() error = %v, want nil", err)
	}

	if jh.assignCalls != 1 {
		t.Fatalf("job.Assign called %d times, want 1", jh.assignCalls)
	}
	if jh.assignedTo != ph {
		t.Fatalf("job.Assign was called with the wrong processHandle")
	}
	if th.resumeCalls != 1 {
		t.Fatalf("thread.Resume called %d times, want 1", th.resumeCalls)
	}
	// [JD-4]: thread handle closed immediately after ResumeThread succeeds.
	if th.closeCalls != 1 {
		t.Fatalf("thread.Close called %d times, want 1", th.closeCalls)
	}
	// Process handle must NOT be closed by the choreography -- its
	// lifetime extends to the run's terminal state (closed elsewhere).
	if ph.closed {
		t.Fatalf("processHandle was closed by assignAndResume; it must outlive this call")
	}

	wantOrder := []string{"job.assign", "thread.resume", "thread.close"}
	if !equalStrings(order, wantOrder) {
		t.Fatalf("call order = %v, want %v", order, wantOrder)
	}
}

func TestAssignAndResume_AssignFails_NeverResumesButStillClosesThread(t *testing.T) {
	ph := &fakeProcessHandle{}
	assignErr := errors.New("assign to job object failed")
	jh := &fakeJobHandle{assignErr: assignErr}
	th := &fakeThreadHandle{}

	err := assignAndResume(ph, jh, th)
	if err == nil {
		t.Fatalf("assignAndResume() error = nil, want non-nil (assign failure)")
	}
	if !errors.Is(err, assignErr) {
		t.Fatalf("assignAndResume() error = %v, want wrapping %v", err, assignErr)
	}
	if th.resumeCalls != 0 {
		t.Fatalf("thread.Resume called %d times, want 0 (assign failed, must not resume a process outside the job)", th.resumeCalls)
	}
	// Even on failure, the thread handle is not leaked.
	if th.closeCalls != 1 {
		t.Fatalf("thread.Close called %d times, want 1 (cleanup on failure)", th.closeCalls)
	}
	if ph.closed {
		t.Fatalf("processHandle was closed by assignAndResume on assign failure; caller owns cleanup")
	}
}

func TestAssignAndResume_ResumeFails_ThreadStillClosed(t *testing.T) {
	ph := &fakeProcessHandle{}
	jh := &fakeJobHandle{}
	resumeErr := errors.New("resume thread failed")
	th := &fakeThreadHandle{resumeErr: resumeErr}

	err := assignAndResume(ph, jh, th)
	if err == nil {
		t.Fatalf("assignAndResume() error = nil, want non-nil (resume failure)")
	}
	if !errors.Is(err, resumeErr) {
		t.Fatalf("assignAndResume() error = %v, want wrapping %v", err, resumeErr)
	}
	if jh.assignCalls != 1 {
		t.Fatalf("job.Assign called %d times, want 1 (assign happens before resume)", jh.assignCalls)
	}
	if th.closeCalls != 1 {
		t.Fatalf("thread.Close called %d times, want 1 ([JD-4] no leaked thread handle on resume failure)", th.closeCalls)
	}
}

// recordingJobHandle wraps a jobHandle to additionally invoke a recorder
// callback on Assign, used only to capture cross-object call ordering in
// the happy-path test above.
type recordingJobHandle struct {
	assign func(processHandle) error
	jh     jobHandle
}

func (r *recordingJobHandle) Assign(ph processHandle) error { return r.assign(ph) }
func (r *recordingJobHandle) Close() error                  { return r.jh.Close() }

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
