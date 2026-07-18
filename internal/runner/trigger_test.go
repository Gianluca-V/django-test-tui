package runner

import (
	"testing"
	"time"

	"github.com/gianluca-v/django-test-tui/internal/pyshim"
)

// waitForFallback blocks until either r.Fallback() delivers a signal or the
// timeout elapses, in which case it fails the test.
func waitForFallbackSignal(t *testing.T, r *Run, d time.Duration) pyshim.FallbackSignal {
	t.Helper()
	select {
	case sig := <-r.Fallback():
		return sig
	case <-time.After(d):
		t.Fatalf("timed out waiting for a fallback signal")
		return pyshim.FallbackSignal{}
	}
}

func assertNoFallbackSignal(t *testing.T, r *Run, d time.Duration) {
	t.Helper()
	select {
	case sig := <-r.Fallback():
		t.Fatalf("unexpected fallback signal: %+v", sig)
	case <-time.After(d):
	}
}

// TestRun_Trigger_ZeroEventsOnExit covers fallback trigger (a): the child
// process exits (stdout observes EOF) having produced zero parseable NDJSON
// events -- an immediate catch-all, no stderr signature match required to
// route to the confirmation prompt.
func TestRun_Trigger_ZeroEventsOnExit(t *testing.T) {
	stdout := newBlockingReadCloser()
	stderr := newBlockingReadCloser()
	fc := &fakeCancelable{}

	r := newRun(stdout, stderr, fc.cancel, &fakeProcessHandle{})

	// Neither reader ever sees a single valid NDJSON line -- just EOF.
	stdout.release()
	stderr.release()

	sig := waitForFallbackSignal(t, r, 2*time.Second)
	if sig.Reason != pyshim.FallbackReasonZeroEvents {
		t.Fatalf("Reason = %v, want FallbackReasonZeroEvents", sig.Reason)
	}

	waitFor(t, r.Done(), 2*time.Second, "run Done() after zero-event exit")
}

// TestRun_Trigger_ZeroEventsOnExit_NonMatchingSignature_StillFires proves
// the catch-all nature of trigger (a): even when the raw stderr matches
// none of the known failure signatures, the fallback signal still fires
// (Signature is simply empty) -- it is never silently treated as a real
// result.
func TestRun_Trigger_ZeroEventsOnExit_NonMatchingSignature_StillFires(t *testing.T) {
	stdout := newBlockingReadCloser()
	stderr := newBlockingReadCloser()
	fc := &fakeCancelable{}

	r := newRun(stdout, stderr, fc.cancel, &fakeProcessHandle{})

	stderr.push([]byte("django.db.utils.OperationalError: no such table: app_widget"))
	stdout.release()
	stderr.release()

	sig := waitForFallbackSignal(t, r, 2*time.Second)
	if sig.Reason != pyshim.FallbackReasonZeroEvents {
		t.Fatalf("Reason = %v, want FallbackReasonZeroEvents", sig.Reason)
	}
	if sig.Signature != "" {
		t.Fatalf("Signature = %q, want empty (non-matching stderr)", sig.Signature)
	}
}

// TestRun_Trigger_ZeroEventsOnExit_MatchingSignature_LabelsThePrompt
// triangulates trigger (a) against stderr that DOES match a known
// signature: the fallback signal must carry that label.
func TestRun_Trigger_ZeroEventsOnExit_MatchingSignature_LabelsThePrompt(t *testing.T) {
	stdout := newBlockingReadCloser()
	stderr := newBlockingReadCloser()
	fc := &fakeCancelable{}

	r := newRun(stdout, stderr, fc.cancel, &fakeProcessHandle{})

	stderr.push([]byte("ModuleNotFoundError: No module named 'runnershim_deadbeef'"))
	// The stderr reader goroutine drains stderrBuf independently of the
	// stdout reader goroutine that will fire the trigger -- wait until the
	// pushed bytes are actually captured before releasing stdout, so the
	// trigger's StderrSnapshot() is guaranteed to see them (otherwise this
	// is a genuine race between two independent goroutines, not a
	// production bug: the ring buffer captures "for the run's lifetime",
	// with no ordering guarantee relative to stdout's own EOF).
	waitForStderrSnapshotContains(t, r, "ModuleNotFoundError", 2*time.Second)
	stdout.release()
	stderr.release()

	sig := waitForFallbackSignal(t, r, 2*time.Second)
	if sig.Signature != "shim import failure" {
		t.Fatalf("Signature = %q, want %q", sig.Signature, "shim import failure")
	}
}

func waitForStderrSnapshotContains(t *testing.T, r *Run, substr string, d time.Duration) {
	t.Helper()
	deadline := time.After(d)
	for {
		if containsSubstring(string(r.StderrSnapshot()), substr) {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for StderrSnapshot() to contain %q", substr)
		case <-time.After(time.Millisecond):
		}
	}
}

// TestRun_Trigger_DoesNotFire_WhenEventsWereObserved proves the negative
// case: a run that produced at least one valid NDJSON event before exiting
// must NOT trigger the zero-events fallback, even though the run never
// reached run_end (that is the separate "incomplete run" path, owned by
// internal/ui/runscreen -- see design: "Partial-run crash (NOT a fallback
// case)").
func TestRun_Trigger_DoesNotFire_WhenEventsWereObserved(t *testing.T) {
	stdout := newBlockingReadCloser()
	stderr := newBlockingReadCloser()
	fc := &fakeCancelable{}

	r := newRun(stdout, stderr, fc.cancel, &fakeProcessHandle{})

	stdout.push([]byte(`{"v":1,"event":"run_start","ts":1,"run_id":"abc"}` + "\n"))
	// Drain the one event so the reader goroutine can proceed to EOF.
	<-r.Events()
	stdout.release()
	stderr.release()

	waitFor(t, r.Done(), 2*time.Second, "run Done()")
	assertNoFallbackSignal(t, r, 200*time.Millisecond)
}

// TestRun_Trigger_MalformedThresholdCrossedMidRun covers fallback trigger
// (c): once the decoder's per-run malformed-line counter crosses its
// threshold, the run must signal FallbackReasonMalformedThreshold -- even
// though the run may still be producing (untrustworthy) events.
//
// pyshim.Decoder.Next() only returns once it finds a valid line or the
// reader is exhausted (its internal skip loop never yields mid-scan), so
// this test releases the stream right after pushing the malformed lines --
// the resulting io.EOF is what lets the reader goroutine observe the
// crossed threshold and fire the trigger.
func TestRun_Trigger_MalformedThresholdCrossedMidRun(t *testing.T) {
	stdout := newBlockingReadCloser()
	stderr := newBlockingReadCloser()
	fc := &fakeCancelable{}

	r := newRun(stdout, stderr, fc.cancel, &fakeProcessHandle{})

	// One valid event first, so this is genuinely "an otherwise-live run"
	// (not the zero-events case) before the stream corrupts.
	stdout.push([]byte(`{"v":1,"event":"run_start","ts":1,"run_id":"abc"}` + "\n"))
	<-r.Events()

	for i := 0; i < pyshim.MalformedLineThreshold; i++ {
		stdout.push([]byte("not json at all\n"))
	}
	stdout.release()
	stderr.release()

	sig := waitForFallbackSignal(t, r, 2*time.Second)
	if sig.Reason != pyshim.FallbackReasonMalformedThreshold {
		t.Fatalf("Reason = %v, want FallbackReasonMalformedThreshold", sig.Reason)
	}

	waitFor(t, r.Done(), 2*time.Second, "run Done() after malformed-threshold trigger")
}

// TestRun_Trigger_StartupTimeout covers fallback trigger (b): the process
// is still running (no EOF) but no run_start arrives within the configured
// startup timeout window.
func TestRun_Trigger_StartupTimeout(t *testing.T) {
	restore := setFallbackStartupTimeoutForTest(20 * time.Millisecond)
	defer restore()

	stdout := newBlockingReadCloser()
	stderr := newBlockingReadCloser()
	fc := &fakeCancelable{}

	r := newRun(stdout, stderr, fc.cancel, &fakeProcessHandle{})
	// Neither released nor fed any data -- the process is "still running".

	sig := waitForFallbackSignal(t, r, 2*time.Second)
	if sig.Reason != pyshim.FallbackReasonStartupTimeout {
		t.Fatalf("Reason = %v, want FallbackReasonStartupTimeout", sig.Reason)
	}

	stdout.release()
	stderr.release()
	waitFor(t, r.Done(), 2*time.Second, "run Done() after startup-timeout trigger cleanup")
}

// TestRun_Trigger_StartupTimeout_DoesNotFire_WhenRunStartArrivesInTime
// triangulates trigger (b): a run_start observed before the timeout elapses
// must suppress the startup-timeout trigger entirely.
func TestRun_Trigger_StartupTimeout_DoesNotFire_WhenRunStartArrivesInTime(t *testing.T) {
	restore := setFallbackStartupTimeoutForTest(2 * time.Second)
	defer restore()

	stdout := newBlockingReadCloser()
	stderr := newBlockingReadCloser()
	fc := &fakeCancelable{}

	r := newRun(stdout, stderr, fc.cancel, &fakeProcessHandle{})

	stdout.push([]byte(`{"v":1,"event":"run_start","ts":1,"run_id":"abc"}` + "\n"))
	<-r.Events()

	assertNoFallbackSignal(t, r, 500*time.Millisecond)

	stdout.release()
	stderr.release()
	waitFor(t, r.Done(), 2*time.Second, "run Done()")
}

// TestRun_Trigger_FiresAtMostOnce proves a run only ever delivers a single
// fallback signal even if multiple trigger conditions could apply (here:
// startup timeout fires, then the process happens to exit with zero
// events too) -- the channel is buffered exactly once and guarded by a
// sync.Once, so a second internal trigger attempt must not block or panic.
func TestRun_Trigger_FiresAtMostOnce(t *testing.T) {
	restore := setFallbackStartupTimeoutForTest(20 * time.Millisecond)
	defer restore()

	stdout := newBlockingReadCloser()
	stderr := newBlockingReadCloser()
	fc := &fakeCancelable{}

	r := newRun(stdout, stderr, fc.cancel, &fakeProcessHandle{})

	// Let the startup-timeout trigger fire first.
	first := waitForFallbackSignal(t, r, 2*time.Second)
	if first.Reason != pyshim.FallbackReasonStartupTimeout {
		t.Fatalf("Reason = %v, want FallbackReasonStartupTimeout", first.Reason)
	}

	// Now let the run exit with zero events too -- must not deliver a
	// second signal (channel already drained above; a second send would
	// block forever without sync.Once, timing this test out).
	stdout.release()
	stderr.release()
	waitFor(t, r.Done(), 2*time.Second, "run Done()")
	assertNoFallbackSignal(t, r, 200*time.Millisecond)
}
