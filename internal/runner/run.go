package runner

import (
	"context"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/gianluca-v/django-test-tui/internal/pyshim"
)

// Run represents one spawned test-run child process for its entire
// lifecycle: decoded NDJSON events (bridged from stdout via
// pyshim.Decoder), a raw-stderr ring buffer for the failure-signature
// heuristic, and cancellation.
//
// Done-signal ordering (see design: Concurrency & cancellation): Done()
// closes only once BOTH the stdout and stderr reader goroutines have
// observed EOF/exit -- never merely because Cancel() was dispatched. A new
// run must not start until the previous run's Done() channel has closed.
type Run struct {
	events chan pyshim.Event
	done   chan struct{}

	stderrBuf *ringBuffer

	cancelOnce sync.Once
	cancelErr  error
	cancelFn   func() error

	ph processHandle

	// fallback delivers at most one FallbackSignal for this run's entire
	// lifetime (see design: "Fallback triggers"). Buffered (capacity 1) and
	// guarded by fallbackOnce so any of the three trigger sites can call
	// triggerFallback unconditionally without coordinating with each other.
	fallback     chan pyshim.FallbackSignal
	fallbackOnce sync.Once

	// runStarted closes exactly once a run_start event is decoded --
	// trigger (b)'s startup-timeout watchdog waits on it to know it no
	// longer needs to fire.
	runStarted     chan struct{}
	runStartedOnce sync.Once
}

// newRun starts the reader goroutines bridging stdout (NDJSON, via
// pyshim.Decoder) and stderr (raw bytes, into the bounded ring buffer) and
// wires cancellation dispatch. newRun is deliberately independent of how
// stdout/stderr/cancelFn/ph were obtained: spawn_windows.go and
// spawn_linux.go each construct real OS-backed values and hand them to
// newRun; tests hand it fakes, exercising the full choreography with zero
// real OS calls.
func newRun(stdout, stderr io.ReadCloser, cancelFn func() error, ph processHandle) *Run {
	r := &Run{
		events:     make(chan pyshim.Event, 256),
		done:       make(chan struct{}),
		stderrBuf:  newRingBuffer(stderrRingCapacity),
		cancelFn:   cancelFn,
		ph:         ph,
		fallback:   make(chan pyshim.FallbackSignal, 1),
		runStarted: make(chan struct{}),
	}

	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		defer stdout.Close()
		dec := pyshim.NewDecoder(stdout)
		sawEvent := false
		for {
			ev, err := dec.Next()
			if err == nil {
				sawEvent = true
				if ev.Event == pyshim.EventRunStart {
					r.runStartedOnce.Do(func() { close(r.runStarted) })
				}
			}
			// Checked after every Next() call (whether it returned an
			// event or an error) -- see design: "Stream-corruption
			// threshold mid-run" (fallback trigger (c)). The decoder's own
			// internal skip loop only yields back to this goroutine once
			// it finds a valid line or the reader is exhausted, so this is
			// the earliest point this goroutine can observe the crossing.
			if dec.MalformedThresholdCrossed() {
				r.triggerFallback(pyshim.FallbackReasonMalformedThreshold)
			}
			if err != nil {
				break
			}
			r.events <- ev
		}
		if !sawEvent {
			// Fallback trigger (a): immediate / catch-all -- the child
			// process exited with zero parseable NDJSON events observed,
			// no signature match required (see design: "Fallback
			// triggers").
			r.triggerFallback(pyshim.FallbackReasonZeroEvents)
		}
	}()

	go func() {
		defer wg.Done()
		defer stderr.Close()
		buf := make([]byte, 4096)
		for {
			n, err := stderr.Read(buf)
			if n > 0 {
				r.stderrBuf.Write(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()

	go r.watchStartupTimeout()

	go func() {
		// Confirmed done-signal: only once BOTH readers have actually
		// exited (not merely once Cancel() was dispatched) do we close
		// events and signal Done. See design: "Before a new run may
		// start, the previous run's reader goroutine must have exited
		// and its channel closed."
		wg.Wait()
		close(r.events)
		if r.ph != nil {
			// [JD-4]: the process handle is closed at the run's terminal
			// state, never deferred to process exit.
			r.ph.Close()
		}
		close(r.done)
	}()

	return r
}

// watchStartupTimeout implements fallback trigger (b): the process is still
// running but no run_start has arrived within fallbackStartupTimeout (see
// design: "Fallback triggers" -> "Startup timeout"). It self-cancels via
// r.done so it never fires after the run has already reached a terminal
// state.
func (r *Run) watchStartupTimeout() {
	select {
	case <-r.runStarted:
		return
	case <-r.done:
		return
	case <-time.After(currentFallbackStartupTimeout()):
		r.triggerFallback(pyshim.FallbackReasonStartupTimeout)
	}
}

// triggerFallback fires the fallback signal for reason exactly once for
// this run's lifetime (fallbackOnce), snapshotting the raw-stderr ring
// buffer and matching it against the known failure signatures for the
// confirmation prompt's label (see design: "Signature-heuristic data
// source" -- used only for labeling, never as a trigger condition itself).
func (r *Run) triggerFallback(reason pyshim.FallbackReason) {
	r.fallbackOnce.Do(func() {
		snap := r.StderrSnapshot()
		r.fallback <- pyshim.FallbackSignal{
			Reason:    reason,
			Signature: MatchSignature(snap),
			Stderr:    snap,
		}
	})
}

// Fallback returns the channel that delivers at most one FallbackSignal for
// this run, once (if ever) one of the three fallback triggers fires. It is
// never closed -- a run that never triggers fallback simply never sends on
// it; callers select on this alongside Done() (see design: "Fallback
// triggers").
func (r *Run) Fallback() <-chan pyshim.FallbackSignal { return r.fallback }

// Events returns the channel of decoded NDJSON events, delivered in stream
// order. It is safe to range over; it closes once the stdout reader
// goroutine exits.
func (r *Run) Events() <-chan pyshim.Event { return r.events }

// Done is closed once BOTH reader goroutines have exited and the process
// handle has been closed -- the confirmed done-signal a caller must wait on
// before starting a new run.
func (r *Run) Done() <-chan struct{} { return r.done }

// StderrSnapshot returns the current contents of the bounded raw-stderr
// ring buffer (last stderrRingCapacity bytes), used only by the
// failure-signature heuristic -- never protocol data.
func (r *Run) StderrSnapshot() []byte { return r.stderrBuf.Snapshot() }

// WatchContext implements the "context cancel -> killTree" half of the
// cancellation flow (see design: Concurrency & cancellation): it starts a
// goroutine that calls Cancel() once ctx is done. The goroutine exits as
// soon as either ctx is cancelled (after dispatching Cancel) or the run
// reaches Done() on its own, whichever happens first -- it never leaks
// past the run's lifetime.
func (r *Run) WatchContext(ctx context.Context) {
	go func() {
		select {
		case <-ctx.Done():
			r.Cancel()
		case <-r.done:
		}
	}()
}

// Cancel dispatches the process-tree kill exactly once, regardless of how
// many times it is called. It does not wait for Done(): callers must wait
// on Done() separately to get the confirmed signal that the reader
// goroutines have actually exited before starting a new run.
func (r *Run) Cancel() error {
	r.cancelOnce.Do(func() {
		if r.cancelFn == nil {
			return
		}
		if err := r.cancelFn(); err != nil {
			r.cancelErr = fmt.Errorf("runner: cancel: %w", err)
		}
	})
	return r.cancelErr
}
