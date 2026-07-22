package orchestration

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/gianluca-v/django-test-tui/internal/pyshim"
)

// defaultTeardownTimeout bounds how long teardownAndFinish waits for EACH
// individual provider's Teardown call to complete on the detached context,
// so a single hung Teardown (e.g. a command provider whose subprocess never
// exits) cannot block Run.Done() -- and therefore the UI -- forever (see
// fix: "bounded teardown deadline"). The budget is per-provider (not one
// shared deadline for the whole LIFO sweep) so a provider that times out
// does not starve every provider still queued behind it of their own
// chance to tear down cleanly. Providers are still given a detached base
// context so a user cancel doesn't insta-abort cleanup; this timeout is a
// backstop for providers that ignore context cancellation entirely. Tests
// may override this package variable to avoid waiting out the real
// default.
var defaultTeardownTimeout = 30 * time.Second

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

// TeardownReporter is implemented by *Run in addition to the RunHandle
// shape, mirroring SetupReporter: TeardownError returns nil unless one or
// more providers' Teardown failed, panicked, or timed out, in which case it
// aggregates every such failure (via errors.Join) so failed cleanup (a
// leftover DB, a lingering service) is observable instead of silently
// discarded.
type TeardownReporter interface {
	TeardownError() error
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

	// mu guards cancelled, inner, setupErr, and teardownErr -- the same lock
	// protects the "did Cancel already fire" flag and the "has the inner run
	// been stored yet" state, closing the cancel-forward-to-inner-run race
	// (see design: mirrors run.go's done-signal mutex+flag ordering).
	mu          sync.Mutex
	cancelled   bool
	inner       InnerRunHandle
	setupErr    error
	teardownErr error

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
// a detached, timeout-bounded context -- not r.ctx, which may already be
// cancelled; teardown must not be aborted by the very cancellation that
// triggered it (see design: "detached context+timeout, NOT the cancelled
// ctx"). The detached context carries defaultTeardownTimeout as a backstop:
// each provider's Teardown additionally runs on its own goroutine so that
// even a Teardown which ignores context cancellation entirely and blocks
// forever cannot stall the sweep -- teardownOneBounded gives up waiting on
// it once the deadline passes and moves on to the next provider, so
// Run.Done() (and therefore the UI) is always bounded. A panicking Teardown
// is recovered per-provider so it cannot abort the rest of the LIFO sweep or
// crash the process; every failure (error, panic, or timeout) is aggregated
// via errors.Join and exposed through TeardownError(). It then closes events
// and done. sync.Once guarantees this body runs exactly once regardless of
// which of the three convergence paths (run-complete, setup-failure,
// cancel) reaches it and however many of them race; in practice
// teardownAndFinish is only ever invoked from the single lifecycle
// goroutine, never concurrently, but the Once remains as the documented
// exactly-once guarantee across those three call sites.
func (r *Run) teardownAndFinish(started []Provider) {
	r.teardownOnce.Do(func() {
		var errs []error
		for i := len(started) - 1; i >= 0; i-- {
			if err := r.teardownOneBounded(context.Background(), started[i]); err != nil {
				errs = append(errs, err)
			}
		}

		r.mu.Lock()
		r.teardownErr = errors.Join(errs...)
		r.mu.Unlock()

		close(r.events)
		close(r.done)
	})
}

// teardownOneBounded derives its own defaultTeardownTimeout deadline from
// parent (kept detached -- see teardownAndFinish) and runs one provider's
// Teardown on its own goroutine, waiting up to that deadline. Each provider
// gets a FRESH budget -- not a shared deadline for the whole LIFO sweep --
// so a provider that times out does not starve the providers still queued
// behind it. If Teardown returns (with or without an error, or via a
// recovered panic), that result is returned directly. If the deadline
// elapses first -- e.g. because the provider ignores ctx and blocks forever
// -- teardownOneBounded gives up waiting and returns a timeout error; the
// abandoned goroutine is not force-killed (Go provides no way to preempt a
// blocked call), but it no longer blocks the pipeline.
func (r *Run) teardownOneBounded(parent context.Context, p Provider) error {
	ctx, cancel := context.WithTimeout(parent, defaultTeardownTimeout)
	defer cancel()

	result := make(chan error, 1)
	go func() {
		result <- safeTeardown(ctx, p)
	}()
	select {
	case err := <-result:
		if err != nil {
			return fmt.Errorf("%s: %w", p.Name(), err)
		}
		return nil
	case <-ctx.Done():
		return fmt.Errorf("%s: teardown timed out: %w", p.Name(), ctx.Err())
	}
}

// safeTeardown calls p.Teardown(ctx) and recovers any panic it raises,
// converting it into an error instead of unwinding the calling goroutine
// (see design: a panicking Teardown must not crash the process or abort the
// rest of the LIFO stack).
func safeTeardown(ctx context.Context, p Provider) (err error) {
	defer func() {
		if rec := recover(); rec != nil {
			err = fmt.Errorf("teardown panicked: %v", rec)
		}
	}()
	return p.Teardown(ctx)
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

// TeardownError returns the aggregated (errors.Join) error from every
// provider whose Teardown failed, panicked, or timed out during the LIFO
// sweep, or nil if every provider tore down cleanly. It implements
// TeardownReporter.
func (r *Run) TeardownError() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.teardownErr
}
