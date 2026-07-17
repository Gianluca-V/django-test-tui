package runner

import (
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/gianluca-v/django-test-tui/internal/pyshim"
)

// blockingReadCloser is an io.ReadCloser whose Read blocks until either data
// is pushed via push() or release() is called (simulating EOF, i.e. the
// remote write end finally closing). This lets tests control precisely when
// the reader goroutine observes "no more data" without any real process or
// OS pipe.
type blockingReadCloser struct {
	mu       sync.Mutex
	data     []byte
	released bool
	closed   bool
	signal   chan struct{}
}

func newBlockingReadCloser() *blockingReadCloser {
	return &blockingReadCloser{signal: make(chan struct{}, 1)}
}

func (b *blockingReadCloser) push(p []byte) {
	b.mu.Lock()
	b.data = append(b.data, p...)
	b.mu.Unlock()
	select {
	case b.signal <- struct{}{}:
	default:
	}
}

func (b *blockingReadCloser) release() {
	b.mu.Lock()
	b.released = true
	b.mu.Unlock()
	select {
	case b.signal <- struct{}{}:
	default:
	}
}

func (b *blockingReadCloser) Read(p []byte) (int, error) {
	for {
		b.mu.Lock()
		if len(b.data) > 0 {
			n := copy(p, b.data)
			b.data = b.data[n:]
			b.mu.Unlock()
			return n, nil
		}
		if b.released {
			b.mu.Unlock()
			return 0, io.EOF
		}
		b.mu.Unlock()
		<-b.signal
	}
}

func (b *blockingReadCloser) Close() error {
	b.mu.Lock()
	b.closed = true
	b.released = true
	b.mu.Unlock()
	select {
	case b.signal <- struct{}{}:
	default:
	}
	return nil
}

// fakeCancelable stands in for the process-tree kill dispatch (killTree),
// letting cancel-dispatch behavior be tested without any real OS process.
type fakeCancelable struct {
	mu     sync.Mutex
	calls  int
	err    error
	onCall func()
}

func (f *fakeCancelable) cancel() error {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	if f.onCall != nil {
		f.onCall()
	}
	return f.err
}

func (f *fakeCancelable) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func waitFor(t *testing.T, ch <-chan struct{}, d time.Duration, msg string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(d):
		t.Fatalf("timed out waiting for %s", msg)
	}
}

func assertNotYetClosed(t *testing.T, ch <-chan struct{}, msg string) {
	t.Helper()
	select {
	case <-ch:
		t.Fatalf("%s: channel closed too early", msg)
	default:
	}
}

func TestRun_EventsDeliversDecodedEventsFromStdout(t *testing.T) {
	stdout := newBlockingReadCloser()
	stderr := newBlockingReadCloser()
	fc := &fakeCancelable{}

	r := newRun(stdout, stderr, fc.cancel, &fakeProcessHandle{})

	stdout.push([]byte(`{"v":1,"event":"run_start","ts":1,"run_id":"abc"}` + "\n"))
	stdout.release()
	stderr.release()

	select {
	case ev := <-r.Events():
		if ev.Event != pyshim.EventRunStart {
			t.Fatalf("Events() delivered %v, want run_start", ev.Event)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for decoded event")
	}

	waitFor(t, r.Done(), 2*time.Second, "run Done() after both readers drained")
}

func TestRun_DoneSignalOrdering_NotClosedUntilBothReadersExit(t *testing.T) {
	stdout := newBlockingReadCloser()
	stderr := newBlockingReadCloser()
	fc := &fakeCancelable{}

	r := newRun(stdout, stderr, fc.cancel, &fakeProcessHandle{})

	// Neither reader has hit EOF yet -- Done() must not be closed, and
	// dispatching Cancel() alone (without the readers actually observing
	// EOF) must not fake a done-signal either.
	assertNotYetClosed(t, r.Done(), "before any reader observed EOF")

	if err := r.Cancel(); err != nil {
		t.Fatalf("Cancel() error = %v, want nil", err)
	}
	if fc.callCount() != 1 {
		t.Fatalf("cancel dispatched %d times, want 1", fc.callCount())
	}
	assertNotYetClosed(t, r.Done(), "immediately after Cancel() dispatch, before readers actually exit")

	// Release only stdout -- stderr reader is still "running".
	stdout.release()
	assertNotYetClosed(t, r.Done(), "after only stdout reader exited")

	// Now release stderr too -- only now may Done() close.
	stderr.release()
	waitFor(t, r.Done(), 2*time.Second, "run Done() after both readers drained following cancel")
}

func TestRun_Cancel_IsIdempotent(t *testing.T) {
	stdout := newBlockingReadCloser()
	stderr := newBlockingReadCloser()
	fc := &fakeCancelable{}

	r := newRun(stdout, stderr, fc.cancel, &fakeProcessHandle{})

	if err := r.Cancel(); err != nil {
		t.Fatalf("first Cancel() error = %v, want nil", err)
	}
	if err := r.Cancel(); err != nil {
		t.Fatalf("second Cancel() error = %v, want nil", err)
	}
	if fc.callCount() != 1 {
		t.Fatalf("cancel dispatched %d times across two Cancel() calls, want 1 (idempotent)", fc.callCount())
	}

	stdout.release()
	stderr.release()
	waitFor(t, r.Done(), 2*time.Second, "run Done() after cleanup")
}

func TestRun_Cancel_PropagatesDispatchError(t *testing.T) {
	stdout := newBlockingReadCloser()
	stderr := newBlockingReadCloser()
	wantErr := errors.New("kill tree failed")
	fc := &fakeCancelable{err: wantErr}

	r := newRun(stdout, stderr, fc.cancel, &fakeProcessHandle{})

	if err := r.Cancel(); !errors.Is(err, wantErr) {
		t.Fatalf("Cancel() error = %v, want wrapping %v", err, wantErr)
	}

	stdout.release()
	stderr.release()
	waitFor(t, r.Done(), 2*time.Second, "run Done() even after a failed cancel dispatch")
}

// TestRun_ProcessHandleClosedOnlyAtTerminalState covers [JD-4] at the Run
// level: the retained process handle must be closed once (and only once)
// the run reaches a terminal state (here: both readers drained, i.e. the
// process has exited), never eagerly and never left open.
func TestRun_ProcessHandleClosedOnlyAtTerminalState(t *testing.T) {
	stdout := newBlockingReadCloser()
	stderr := newBlockingReadCloser()
	fc := &fakeCancelable{}
	ph := &fakeProcessHandle{}

	r := newRun(stdout, stderr, fc.cancel, ph)

	if ph.closed {
		t.Fatalf("processHandle closed before the run reached a terminal state")
	}

	stdout.release()
	stderr.release()
	waitFor(t, r.Done(), 2*time.Second, "run Done()")

	if !ph.closed {
		t.Fatalf("processHandle was not closed at the run's terminal state")
	}
}

func TestRun_StderrRingBufferCapturesRawBytes(t *testing.T) {
	stdout := newBlockingReadCloser()
	stderr := newBlockingReadCloser()
	fc := &fakeCancelable{}

	r := newRun(stdout, stderr, fc.cancel, &fakeProcessHandle{})

	stderr.push([]byte("ModuleNotFoundError: No module named 'runnershim'"))
	stdout.release()
	stderr.release()
	waitFor(t, r.Done(), 2*time.Second, "run Done()")

	snap := string(r.StderrSnapshot())
	if want := "ModuleNotFoundError"; !containsSubstring(snap, want) {
		t.Fatalf("StderrSnapshot() = %q, want it to contain %q", snap, want)
	}
}

func TestRun_WatchContext_CancelsOnContextDone(t *testing.T) {
	stdout := newBlockingReadCloser()
	stderr := newBlockingReadCloser()
	fc := &fakeCancelable{}

	r := newRun(stdout, stderr, fc.cancel, &fakeProcessHandle{})
	ctx, cancel := context.WithCancel(context.Background())
	r.WatchContext(ctx)

	assertNotYetClosed(t, r.Done(), "before context cancellation")

	cancel()

	deadline := time.After(2 * time.Second)
	for fc.callCount() == 0 {
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for context cancellation to dispatch Cancel()")
		case <-time.After(time.Millisecond):
		}
	}

	stdout.release()
	stderr.release()
	waitFor(t, r.Done(), 2*time.Second, "run Done() after context-triggered cancel")
}

func TestRun_WatchContext_DoesNotCancelOnNaturalCompletion(t *testing.T) {
	stdout := newBlockingReadCloser()
	stderr := newBlockingReadCloser()
	fc := &fakeCancelable{}

	r := newRun(stdout, stderr, fc.cancel, &fakeProcessHandle{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.WatchContext(ctx)

	stdout.release()
	stderr.release()
	waitFor(t, r.Done(), 2*time.Second, "run Done() on natural completion")

	// Give the WatchContext goroutine a moment to have observed Done()
	// (it selects on ctx.Done() vs r.Done(); Done() should win here since
	// ctx is never cancelled).
	time.Sleep(20 * time.Millisecond)
	if fc.callCount() != 0 {
		t.Fatalf("cancel dispatched %d times on natural completion, want 0", fc.callCount())
	}
}

func containsSubstring(s, substr string) bool {
	return len(s) >= len(substr) && (func() bool {
		for i := 0; i+len(substr) <= len(s); i++ {
			if s[i:i+len(substr)] == substr {
				return true
			}
		}
		return false
	})()
}
