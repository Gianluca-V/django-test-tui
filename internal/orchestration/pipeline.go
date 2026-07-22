package orchestration

import (
	"context"
	"fmt"
	"sync"

	"github.com/gianluca-v/django-test-tui/internal/pyshim"
)

// InnerRunHandle is the shape Pipeline needs from the wrapped test run --
// satisfied by *runner.Run without an import (avoiding a
// runner<->orchestration dependency cycle; the real runner.Spawn is wired
// in as a Pipeline.Spawn factory by cmd/runner in a later slice). It is
// intentionally identical in shape to ui.RunHandle.
type InnerRunHandle interface {
	Events() <-chan pyshim.Event
	Done() <-chan struct{}
	Cancel() error
	Fallback() <-chan pyshim.FallbackSignal
}

// SetupReporter is implemented by *Run in addition to the RunHandle shape
// so the run screen can surface a setup failure without ui.RunHandle (or
// any existing fake) needing to change: SetupError returns nil unless
// setup aborted the pipeline, in which case it names the failing provider
// (see design: "Setup-failure surfacing without touching ui.RunHandle").
type SetupReporter interface {
	SetupError() error
}

// Pipeline sequences environment-provider Setup before, and LIFO Teardown
// after, one test run. Providers is the ordered setup list; Spawn wraps the
// mechanism that starts the actual test run (runner.Spawn in production,
// a fake in tests) once every provider's Setup has succeeded.
type Pipeline struct {
	Providers []Provider
	Spawn     func(ctx context.Context) (InnerRunHandle, error)
}

// Run is the async handle returned by Pipeline.Start: it structurally
// satisfies ui.RunHandle (Events/Done/Cancel/Fallback) from t=0, before
// setup has even started, so the UI can cancel-during-setup. See design:
// "Async pipeline handle, not synchronous setup".
type Run struct {
	events   chan pyshim.Event
	done     chan struct{}
	fallback chan pyshim.FallbackSignal

	ctx      context.Context
	cancelFn context.CancelFunc

	// mu guards cancelled, inner, and setupErr -- the same lock protects the
	// "did Cancel already fire" flag and the "has the inner run been
	// stored yet" state, closing the cancel-forward-to-inner-run race (see
	// design: mirrors run.go's done-signal mutex+flag ordering).
	mu        sync.Mutex
	cancelled bool
	inner     InnerRunHandle
	setupErr  error

	cancelOnce sync.Once
	cancelErr  error

	teardownOnce sync.Once
}

// Start runs Providers' Setup in order, then (if all succeed and no cancel
// arrived) spawns the inner run via Spawn, then tears down every
// successfully-set-up provider in reverse (LIFO) order once the inner run
// finishes, setup fails, or the pipeline is cancelled -- whichever comes
// first. It returns immediately; the whole sequence runs on one lifecycle
// goroutine.
func (p Pipeline) Start(ctx context.Context) *Run {
	innerCtx, cancel := context.WithCancel(ctx)
	r := &Run{
		events:   make(chan pyshim.Event, 256),
		done:     make(chan struct{}),
		fallback: make(chan pyshim.FallbackSignal, 1),
		ctx:      innerCtx,
		cancelFn: cancel,
	}
	go r.lifecycle(p)
	return r
}

// lifecycle drives setup -> spawn -> pump -> teardown. It is the single
// goroutine that ever calls Provider.Setup or Pipeline.Spawn.
func (r *Run) lifecycle(p Pipeline) {
	started := make([]Provider, 0, len(p.Providers))

	for _, prov := range p.Providers {
		select {
		case <-r.ctx.Done():
			// Cancelled before this provider's Setup was even attempted --
			// stop starting further providers (see design: "Cancel during
			// setup").
			r.teardownAndFinish(started)
			return
		default:
		}

		if err := prov.Setup(r.ctx); err != nil {
			// A failing Setup is atomic to the pipeline -- it must self-clean
			// its own partial work, so it is never added to started and
			// Teardown is never called for it (see design: "Ordered setup,
			// reverse teardown").
			r.mu.Lock()
			r.setupErr = fmt.Errorf("%s: %w", prov.Name(), err)
			r.mu.Unlock()
			r.teardownAndFinish(started)
			return
		}
		started = append(started, prov)
	}

	// All providers set up. Check (under the same lock Cancel uses) whether
	// a cancel arrived after the last Setup returned but before we decide
	// to spawn -- if so, never spawn the inner run.
	r.mu.Lock()
	if r.cancelled {
		r.mu.Unlock()
		r.teardownAndFinish(started)
		return
	}
	r.mu.Unlock()

	inner, err := p.Spawn(r.ctx)
	if err != nil {
		r.mu.Lock()
		r.setupErr = fmt.Errorf("spawn: %w", err)
		r.mu.Unlock()
		r.teardownAndFinish(started)
		return
	}

	// Store the inner handle and, in the same critical section, check
	// whether Cancel() already fired while Spawn was in flight: if it did,
	// Cancel()'s own call found inner == nil and could not forward, so this
	// goroutine must forward it now -- otherwise the cancel signal is lost
	// (see design: "cancel-forward-to-inner-run race").
	r.mu.Lock()
	r.inner = inner
	cancelledDuringSpawn := r.cancelled
	r.mu.Unlock()
	if cancelledDuringSpawn {
		inner.Cancel()
	}

	var pumpWG sync.WaitGroup
	pumpWG.Add(2)
	go func() {
		defer pumpWG.Done()
		for ev := range inner.Events() {
			r.events <- ev
		}
	}()
	go func() {
		defer pumpWG.Done()
		select {
		case sig := <-inner.Fallback():
			select {
			case r.fallback <- sig:
			default:
			}
		case <-inner.Done():
		}
	}()

	<-inner.Done()
	pumpWG.Wait()
	r.teardownAndFinish(started)
}

// teardownAndFinish tears down started providers in reverse (LIFO) order on
// a detached context -- not r.ctx, which may already be cancelled; teardown
// must not be aborted by the very cancellation that triggered it (see
// design: "detached context+timeout, NOT the cancelled ctx"). It then
// closes events and done. sync.Once guarantees this runs exactly once
// regardless of which of the three convergence paths (run-complete,
// setup-failure, cancel) reaches it, and however many of them race.
func (r *Run) teardownAndFinish(started []Provider) {
	r.teardownOnce.Do(func() {
		teardownCtx := context.Background()
		for i := len(started) - 1; i >= 0; i-- {
			started[i].Teardown(teardownCtx)
		}
		close(r.events)
		close(r.done)
	})
}

// Events returns the channel of decoded NDJSON events forwarded from the
// inner run, in stream order. It closes once the inner run finishes (or
// immediately, with zero events, if setup failed or was cancelled before
// spawning -- see design: "setup-failure emits ZERO events").
func (r *Run) Events() <-chan pyshim.Event { return r.events }

// Done is closed once teardown has completed, after the inner run finished
// (or setup aborted / was cancelled).
func (r *Run) Done() <-chan struct{} { return r.done }

// Fallback returns the channel that forwards at most one FallbackSignal
// from the inner run. It is never closed. A setup failure or a cancel
// before the inner run ever spawns never sends on it (see design:
// "setup-failure... NO fallback signal").
func (r *Run) Fallback() <-chan pyshim.FallbackSignal { return r.fallback }

// Cancel dispatches cancellation exactly once, regardless of how many times
// it is called: it cancels the pipeline's context (stopping further setup
// or aborting a spawn about to happen) and, if the inner run already
// exists, forwards Cancel to it directly.
func (r *Run) Cancel() error {
	r.cancelOnce.Do(func() {
		r.mu.Lock()
		r.cancelled = true
		inner := r.inner
		r.mu.Unlock()

		r.cancelFn()

		if inner != nil {
			r.cancelErr = inner.Cancel()
		}
	})
	return r.cancelErr
}

// SetupError returns the wrapped "<provider>: <err>" error if a provider's
// Setup failed (or the Spawn factory itself failed), or nil otherwise. It
// implements SetupReporter.
func (r *Run) SetupError() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.setupErr
}
