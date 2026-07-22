package orchestration

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gianluca-v/django-test-tui/internal/pyshim"
)

// --- test fakes -------------------------------------------------------
//
// fakeProvider and fakeInnerRun mirror internal/runner/choreography_test.go
// and internal/ui/model_test.go's fakeRunHandle: they record every call so
// tests can assert both outcome and exact call sequence/ordering, with zero
// real OS calls or timers beyond an optional artificial setup delay.

// fakeProvider is a Provider test double whose Setup can fail or delay, and
// whose Setup/Teardown calls are recorded (in order) into shared slices so
// a test can assert LIFO teardown order and "only successfully-set-up
// providers are torn down" across multiple providers sharing one Pipeline.
type fakeProvider struct {
	name       string
	setupErr   error
	setupDelay time.Duration

	// teardownErr, if non-nil, is returned by Teardown after recording.
	teardownErr error
	// teardownPanic, if non-nil, is panicked with instead of returning
	// normally -- used to test that a panicking Teardown is recovered rather
	// than crashing the process or aborting the rest of the LIFO sweep.
	teardownPanic interface{}
	// teardownBlock, if non-nil, is read from (and never sent on by the
	// test) so Teardown blocks forever, ignoring ctx entirely -- simulating
	// a provider whose cleanup does not honor context cancellation, the
	// worst case the bounded-teardown-timeout backstop must survive.
	teardownBlock chan struct{}

	mu            sync.Mutex
	setupRec      *[]string
	teardownRec   *[]string
	teardownCalls int32

	// setupEntered is set the instant Setup is invoked, before any delay or
	// ctx wait, so tests can deterministically poll for "Setup is in flight"
	// instead of relying on a fixed sleep.
	setupEntered int32
}

func (f *fakeProvider) Name() string { return f.name }

func (f *fakeProvider) Setup(ctx context.Context) error {
	atomic.StoreInt32(&f.setupEntered, 1)
	if f.setupDelay > 0 {
		select {
		case <-time.After(f.setupDelay):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if f.setupErr != nil {
		return f.setupErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.setupRec != nil {
		*f.setupRec = append(*f.setupRec, f.name)
	}
	return nil
}

// setupStarted reports whether Setup has been entered, even if it is still
// in flight (e.g. waiting out setupDelay).
func (f *fakeProvider) setupStarted() bool {
	return atomic.LoadInt32(&f.setupEntered) == 1
}

// setupCompleted reports whether Setup has already finished successfully
// (i.e. this provider's name was recorded into setupRec).
func (f *fakeProvider) setupCompleted() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.setupRec == nil {
		return false
	}
	for _, n := range *f.setupRec {
		if n == f.name {
			return true
		}
	}
	return false
}

func (f *fakeProvider) Teardown(ctx context.Context) error {
	atomic.AddInt32(&f.teardownCalls, 1)
	if f.teardownBlock != nil {
		<-f.teardownBlock
	}
	f.mu.Lock()
	if f.teardownRec != nil {
		*f.teardownRec = append(*f.teardownRec, f.name)
	}
	f.mu.Unlock()
	if f.teardownPanic != nil {
		panic(f.teardownPanic)
	}
	return f.teardownErr
}

func (f *fakeProvider) teardownCount() int32 {
	return atomic.LoadInt32(&f.teardownCalls)
}

// fakeInnerRun is an InnerRunHandle test double, mirroring
// internal/ui/model_test.go's fakeRunHandle: real runner.Run closes
// Events() before Done() (see internal/runner/run.go), so finish()
// reproduces that ordering.
type fakeInnerRun struct {
	events   chan pyshim.Event
	done     chan struct{}
	fallback chan pyshim.FallbackSignal

	cancelCalls int32
	cancelErr   error
}

func newFakeInnerRun() *fakeInnerRun {
	return &fakeInnerRun{
		events:   make(chan pyshim.Event),
		done:     make(chan struct{}),
		fallback: make(chan pyshim.FallbackSignal, 1),
	}
}

func (f *fakeInnerRun) Events() <-chan pyshim.Event            { return f.events }
func (f *fakeInnerRun) Done() <-chan struct{}                  { return f.done }
func (f *fakeInnerRun) Fallback() <-chan pyshim.FallbackSignal { return f.fallback }

func (f *fakeInnerRun) Cancel() error {
	atomic.AddInt32(&f.cancelCalls, 1)
	return f.cancelErr
}

func (f *fakeInnerRun) cancelCount() int32 { return atomic.LoadInt32(&f.cancelCalls) }

// finish reproduces runner.Run's confirmed-done ordering: Events() closes
// before Done() closes.
func (f *fakeInnerRun) finish() {
	close(f.events)
	close(f.done)
}

const testTimeout = 5 * time.Second

func waitForDone(t *testing.T, r *Run) {
	t.Helper()
	select {
	case <-r.Done():
	case <-time.After(testTimeout):
		t.Fatal("Run.Done() did not close in time")
	}
}

// --- 2.2: ordered setup, LIFO teardown ---------------------------------

func TestPipeline_OrderedSetup_ReverseTeardown(t *testing.T) {
	var setupOrder, teardownOrder []string
	a := &fakeProvider{name: "A", setupRec: &setupOrder, teardownRec: &teardownOrder}
	b := &fakeProvider{name: "B", setupRec: &setupOrder, teardownRec: &teardownOrder}
	c := &fakeProvider{name: "C", setupRec: &setupOrder, teardownRec: &teardownOrder}

	inner := newFakeInnerRun()
	spawnCalls := 0
	p := Pipeline{
		Providers: []Provider{a, b, c},
		Spawn: func(ctx context.Context) (InnerRunHandle, error) {
			spawnCalls++
			return inner, nil
		},
	}

	r := p.Start(context.Background())

	// Wait deterministically until setup+spawn have happened (the inner
	// handle is stored) instead of sleeping a fixed duration, then finish
	// the inner run to trigger teardown.
	deadline := time.Now().Add(testTimeout)
	for r.currentInner() == nil {
		if time.Now().After(deadline) {
			t.Fatal("inner run never became active")
		}
		time.Sleep(time.Millisecond)
	}
	inner.finish()
	waitForDone(t, r)

	if spawnCalls != 1 {
		t.Fatalf("spawn called %d times, want 1", spawnCalls)
	}
	wantSetup := []string{"A", "B", "C"}
	if !equalStrings(setupOrder, wantSetup) {
		t.Fatalf("setup order = %v, want %v", setupOrder, wantSetup)
	}
	wantTeardown := []string{"C", "B", "A"}
	if !equalStrings(teardownOrder, wantTeardown) {
		t.Fatalf("teardown order = %v, want %v", teardownOrder, wantTeardown)
	}
}

// --- 2.3: setup failure aborts and rolls back --------------------------

func TestPipeline_SetupFailure_AbortsRollsBackNeverSpawns(t *testing.T) {
	var setupOrder, teardownOrder []string
	failErr := errors.New("provider B failed")
	a := &fakeProvider{name: "A", setupRec: &setupOrder, teardownRec: &teardownOrder}
	b := &fakeProvider{name: "B", setupRec: &setupOrder, teardownRec: &teardownOrder, setupErr: failErr}
	c := &fakeProvider{name: "C", setupRec: &setupOrder, teardownRec: &teardownOrder}

	spawnCalls := 0
	p := Pipeline{
		Providers: []Provider{a, b, c},
		Spawn: func(ctx context.Context) (InnerRunHandle, error) {
			spawnCalls++
			return newFakeInnerRun(), nil
		},
	}

	r := p.Start(context.Background())
	waitForDone(t, r)

	if spawnCalls != 0 {
		t.Fatalf("spawn called %d times, want 0 (setup failed)", spawnCalls)
	}
	if c.teardownCount() != 0 {
		t.Fatalf("C.Teardown called, want 0 (C never started)")
	}
	wantTeardown := []string{"B", "A"}
	// B's own Setup failed -- it must self-clean, never appear in the
	// pipeline's rollback teardown; only A (the sole successfully-set-up
	// provider) is torn down.
	wantTeardown = []string{"A"}
	if !equalStrings(teardownOrder, wantTeardown) {
		t.Fatalf("teardown order = %v, want %v", teardownOrder, wantTeardown)
	}

	sr, ok := interface{}(r).(SetupReporter)
	if !ok {
		t.Fatalf("Run does not implement SetupReporter")
	}
	if err := sr.SetupError(); err == nil || !errors.Is(err, failErr) {
		t.Fatalf("SetupError() = %v, want wrapping %v", err, failErr)
	}

	// A setup failure must emit ZERO events and never signal fallback (see
	// design: "Setup-failure surfacing... emits zero events and no fallback
	// signal").
	if ev, ok := <-r.Events(); ok {
		t.Fatalf("Events() delivered %v, want channel closed with zero events", ev)
	}
	select {
	case sig := <-r.Fallback():
		t.Fatalf("Fallback() delivered %v, want no signal", sig)
	default:
	}
}

// --- 2.4: cancel during setup -------------------------------------------

func TestPipeline_CancelDuringSetup_StopsFurtherProvidersTearsDownStarted(t *testing.T) {
	var setupOrder, teardownOrder []string
	a := &fakeProvider{name: "A", setupRec: &setupOrder, teardownRec: &teardownOrder}
	// B delays long enough that the test can call Cancel() while B.Setup is
	// still in flight, before C ever starts.
	b := &fakeProvider{name: "B", setupRec: &setupOrder, teardownRec: &teardownOrder, setupDelay: 300 * time.Millisecond}
	c := &fakeProvider{name: "C", setupRec: &setupOrder, teardownRec: &teardownOrder}

	spawnCalls := 0
	p := Pipeline{
		Providers: []Provider{a, b, c},
		Spawn: func(ctx context.Context) (InnerRunHandle, error) {
			spawnCalls++
			return newFakeInnerRun(), nil
		},
	}

	r := p.Start(context.Background())

	// Wait deterministically until A has finished setup and B's Setup is
	// confirmed in flight (but not finished), instead of sleeping a fixed
	// duration -- see PR2's "Test-Writing Gotchas" note: a fixed sleep can
	// race the goroutine scheduler.
	deadline := time.Now().Add(testTimeout)
	for !a.setupCompleted() || !b.setupStarted() {
		if time.Now().After(deadline) {
			t.Fatal("setup never reached the expected in-flight state (A done, B started)")
		}
		time.Sleep(time.Millisecond)
	}
	if err := r.Cancel(); err != nil {
		t.Fatalf("Cancel() error = %v, want nil", err)
	}

	waitForDone(t, r)

	if spawnCalls != 0 {
		t.Fatalf("spawn called %d times, want 0 (cancelled during setup)", spawnCalls)
	}
	if c.teardownCount() != 0 {
		t.Fatalf("C.Teardown called, want 0 (C never started)")
	}
	// B's Setup observed ctx.Done() and returned an error -- it never
	// completed, so it never appears in setupOrder/teardownOrder either;
	// only A (the sole successfully-set-up provider) is torn down.
	wantTeardown := []string{"A"}
	if !equalStrings(teardownOrder, wantTeardown) {
		t.Fatalf("teardown order = %v, want %v", teardownOrder, wantTeardown)
	}

	// Cancel-during-setup must also emit ZERO events and never signal
	// fallback -- same contract as setup-failure (see design).
	if ev, ok := <-r.Events(); ok {
		t.Fatalf("Events() delivered %v, want channel closed with zero events", ev)
	}
	select {
	case sig := <-r.Fallback():
		t.Fatalf("Fallback() delivered %v, want no signal", sig)
	default:
	}
}

// --- 2.5: cancel after run starts ---------------------------------------

func TestPipeline_CancelAfterRunActive_StopsRunTearsDownAllLIFO(t *testing.T) {
	var setupOrder, teardownOrder []string
	a := &fakeProvider{name: "A", setupRec: &setupOrder, teardownRec: &teardownOrder}
	b := &fakeProvider{name: "B", setupRec: &setupOrder, teardownRec: &teardownOrder}

	inner := newFakeInnerRun()
	p := Pipeline{
		Providers: []Provider{a, b},
		Spawn: func(ctx context.Context) (InnerRunHandle, error) {
			return inner, nil
		},
	}

	r := p.Start(context.Background())

	// Wait for setup to complete and the inner run to be active.
	deadline := time.Now().Add(testTimeout)
	for r.currentInner() == nil {
		if time.Now().After(deadline) {
			t.Fatal("inner run never became active")
		}
		time.Sleep(time.Millisecond)
	}

	if err := r.Cancel(); err != nil {
		t.Fatalf("Cancel() error = %v, want nil", err)
	}
	if inner.cancelCount() != 1 {
		t.Fatalf("inner.Cancel() called %d times, want 1", inner.cancelCount())
	}

	// Simulate the inner run actually stopping in response to Cancel().
	inner.finish()
	waitForDone(t, r)

	wantTeardown := []string{"B", "A"}
	if !equalStrings(teardownOrder, wantTeardown) {
		t.Fatalf("teardown order = %v, want %v", teardownOrder, wantTeardown)
	}
}

// --- 2.6: teardown invoked exactly once, all convergence paths ----------

func TestPipeline_TeardownExactlyOnce_NormalCompletion(t *testing.T) {
	a := &fakeProvider{name: "A"}
	inner := newFakeInnerRun()
	p := Pipeline{
		Providers: []Provider{a},
		Spawn:     func(ctx context.Context) (InnerRunHandle, error) { return inner, nil },
	}
	r := p.Start(context.Background())
	time.Sleep(20 * time.Millisecond)
	inner.finish()
	waitForDone(t, r)
	if a.teardownCount() != 1 {
		t.Fatalf("Teardown called %d times, want exactly 1", a.teardownCount())
	}
}

func TestPipeline_TeardownExactlyOnce_CancelDuringRun(t *testing.T) {
	a := &fakeProvider{name: "A"}
	inner := newFakeInnerRun()
	p := Pipeline{
		Providers: []Provider{a},
		Spawn:     func(ctx context.Context) (InnerRunHandle, error) { return inner, nil },
	}
	r := p.Start(context.Background())
	deadline := time.Now().Add(testTimeout)
	for r.currentInner() == nil {
		if time.Now().After(deadline) {
			t.Fatal("inner run never became active")
		}
		time.Sleep(time.Millisecond)
	}
	r.Cancel()
	inner.finish()
	waitForDone(t, r)
	if a.teardownCount() != 1 {
		t.Fatalf("Teardown called %d times, want exactly 1", a.teardownCount())
	}
}

func TestPipeline_TeardownExactlyOnce_CancelDuringSetup(t *testing.T) {
	var setupOrder []string
	a := &fakeProvider{name: "A", setupRec: &setupOrder}
	b := &fakeProvider{name: "B", setupDelay: 300 * time.Millisecond}
	p := Pipeline{
		Providers: []Provider{a, b},
		Spawn:     func(ctx context.Context) (InnerRunHandle, error) { return newFakeInnerRun(), nil },
	}
	r := p.Start(context.Background())
	deadline := time.Now().Add(testTimeout)
	for !a.setupCompleted() || !b.setupStarted() {
		if time.Now().After(deadline) {
			t.Fatal("setup never reached the expected in-flight state (A done, B started)")
		}
		time.Sleep(time.Millisecond)
	}
	r.Cancel()
	waitForDone(t, r)
	if a.teardownCount() != 1 {
		t.Fatalf("A.Teardown called %d times, want exactly 1", a.teardownCount())
	}
}

func TestPipeline_TeardownExactlyOnce_SetupFailure(t *testing.T) {
	a := &fakeProvider{name: "A"}
	b := &fakeProvider{name: "B", setupErr: errors.New("boom")}
	p := Pipeline{
		Providers: []Provider{a, b},
		Spawn:     func(ctx context.Context) (InnerRunHandle, error) { return newFakeInnerRun(), nil },
	}
	r := p.Start(context.Background())
	waitForDone(t, r)
	if a.teardownCount() != 1 {
		t.Fatalf("A.Teardown called %d times, want exactly 1", a.teardownCount())
	}
}

// TestPipeline_TeardownExactlyOnce_ConcurrentCancelAndNaturalFinish races
// Cancel() against the inner run finishing naturally to prove sync.Once
// dedups teardown regardless of which convergence path "wins" -- run under
// -race.
func TestPipeline_TeardownExactlyOnce_ConcurrentCancelAndNaturalFinish(t *testing.T) {
	for i := 0; i < 20; i++ {
		a := &fakeProvider{name: "A"}
		inner := newFakeInnerRun()
		p := Pipeline{
			Providers: []Provider{a},
			Spawn:     func(ctx context.Context) (InnerRunHandle, error) { return inner, nil },
		}
		r := p.Start(context.Background())
		deadline := time.Now().Add(testTimeout)
		for r.currentInner() == nil {
			if time.Now().After(deadline) {
				t.Fatal("inner run never became active")
			}
			time.Sleep(time.Millisecond)
		}

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			r.Cancel()
		}()
		go func() {
			defer wg.Done()
			inner.finish()
		}()
		wg.Wait()

		waitForDone(t, r)
		if got := a.teardownCount(); got != 1 {
			t.Fatalf("iteration %d: Teardown called %d times, want exactly 1", i, got)
		}
	}
}

// --- cancel-forward-to-inner-run race ------------------------------------

// TestPipeline_CancelForwardRace_NotLost proves that a Cancel() arriving
// while the inner run is being created (Spawn is in flight, before the
// pipeline has stored the handle) is not lost: the pipeline must forward
// Cancel to the inner run once it is stored, exactly once, mirroring
// run.go's done-signal mutex+flag ordering.
func TestPipeline_CancelForwardRace_NotLost(t *testing.T) {
	a := &fakeProvider{name: "A"}
	inner := newFakeInnerRun()
	spawnEntered := make(chan struct{})
	releaseSpawn := make(chan struct{})
	p := Pipeline{
		Providers: []Provider{a},
		Spawn: func(ctx context.Context) (InnerRunHandle, error) {
			close(spawnEntered)
			<-releaseSpawn
			return inner, nil
		},
	}

	r := p.Start(context.Background())

	<-spawnEntered
	// Cancel arrives while Spawn is still executing -- inner does not exist
	// yet in the pipeline's bookkeeping.
	go r.Cancel()
	// Wait deterministically until Cancel() has recorded cancelled=true
	// (which happens inside the same critical section that checks inner ==
	// nil) before releasing Spawn, instead of sleeping a fixed duration --
	// this guarantees Cancel()'s inner==nil check has already run and
	// actually exercises the race window every time.
	deadline := time.Now().Add(testTimeout)
	for !r.isCancelled() {
		if time.Now().After(deadline) {
			t.Fatal("Cancel() never recorded cancelled=true")
		}
		time.Sleep(time.Millisecond)
	}
	close(releaseSpawn)

	deadline = time.Now().Add(testTimeout)
	for inner.cancelCount() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("inner.Cancel() was never called -- cancel-forward race lost the signal")
		}
		time.Sleep(time.Millisecond)
	}
	if inner.cancelCount() != 1 {
		t.Fatalf("inner.Cancel() called %d times, want exactly 1", inner.cancelCount())
	}

	inner.finish()
	waitForDone(t, r)
}

// --- teardown runs on a detached context ---------------------------------

// TestPipeline_TeardownRunsOnDetachedContext proves teardown still gets a
// live (non-cancelled) context even though the pipeline's own ctx was
// cancelled -- teardown must not be aborted by the very cancellation that
// triggered it.
func TestPipeline_TeardownRunsOnDetachedContext(t *testing.T) {
	rec := &recordingCtxProvider{name: "A"}
	// B blocks in Setup (reacting only to ctx cancellation, like
	// fakeProvider's setupDelay) so the test can deterministically cancel
	// while A has already succeeded (and is therefore in `started`, pending
	// teardown) but before the pipeline ever reaches Spawn -- avoiding any
	// dependency on goroutine-scheduling timing.
	b := &fakeProvider{name: "B", setupDelay: time.Hour}
	p := Pipeline{
		Providers: []Provider{rec, b},
		Spawn:     func(ctx context.Context) (InnerRunHandle, error) { return newFakeInnerRun(), nil },
	}
	r := p.Start(context.Background())

	deadline := time.Now().Add(testTimeout)
	for !rec.setupSeen() {
		if time.Now().After(deadline) {
			t.Fatal("A.Setup was never observed")
		}
		time.Sleep(time.Millisecond)
	}
	r.Cancel()
	waitForDone(t, r)

	if rec.teardownCtxErr != nil {
		t.Fatalf("Teardown observed a cancelled context: %v, want a live detached context", rec.teardownCtxErr)
	}
	if !rec.teardownCalled {
		t.Fatalf("Teardown was never called")
	}
}

// recordingCtxProvider's Setup always succeeds; its Teardown records
// whether the context it received was already done.
type recordingCtxProvider struct {
	name string

	mu             sync.Mutex
	setup          bool
	teardownCalled bool
	teardownCtxErr error
}

func (p *recordingCtxProvider) Name() string { return p.name }

func (p *recordingCtxProvider) Setup(ctx context.Context) error {
	p.mu.Lock()
	p.setup = true
	p.mu.Unlock()
	return nil
}

func (p *recordingCtxProvider) setupSeen() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.setup
}

func (p *recordingCtxProvider) Teardown(ctx context.Context) error {
	p.teardownCalled = true
	p.teardownCtxErr = ctx.Err()
	return nil
}

// --- bounded teardown timeout (resilience fix 1) -------------------------

// TestPipeline_TeardownTimeout_HungProviderDoesNotBlockDone proves that a
// provider whose Teardown ignores context cancellation and blocks forever
// (e.g. a command provider whose subprocess never exits) cannot stall
// Run.Done() forever -- teardownOneBounded gives up on it once
// defaultTeardownTimeout elapses, and the rest of the LIFO stack still
// tears down.
func TestPipeline_TeardownTimeout_HungProviderDoesNotBlockDone(t *testing.T) {
	oldTimeout := defaultTeardownTimeout
	defaultTeardownTimeout = 50 * time.Millisecond
	t.Cleanup(func() { defaultTeardownTimeout = oldTimeout })

	var teardownOrder []string
	x := &fakeProvider{name: "X", teardownRec: &teardownOrder}
	hang := &fakeProvider{name: "HANG", teardownRec: &teardownOrder, teardownBlock: make(chan struct{})}
	z := &fakeProvider{name: "Z", teardownRec: &teardownOrder}

	inner := newFakeInnerRun()
	p := Pipeline{
		Providers: []Provider{x, hang, z},
		Spawn:     func(ctx context.Context) (InnerRunHandle, error) { return inner, nil },
	}
	r := p.Start(context.Background())
	deadline := time.Now().Add(testTimeout)
	for r.currentInner() == nil {
		if time.Now().After(deadline) {
			t.Fatal("inner run never became active")
		}
		time.Sleep(time.Millisecond)
	}
	inner.finish()

	start := time.Now()
	waitForDone(t, r)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("Done() took %v to resolve, want bounded by defaultTeardownTimeout (%v)", elapsed, defaultTeardownTimeout)
	}

	// LIFO order is Z, HANG, X: Z tears down before the hang is even
	// attempted, and X (set up before the hang) must still tear down after
	// the hang times out -- a hung provider must not block the rest of the
	// LIFO stack.
	if z.teardownCount() != 1 {
		t.Fatalf("Z.Teardown called %d times, want 1", z.teardownCount())
	}
	if x.teardownCount() != 1 {
		t.Fatalf("X.Teardown called %d times, want 1", x.teardownCount())
	}

	tr, ok := interface{}(r).(TeardownReporter)
	if !ok {
		t.Fatalf("Run does not implement TeardownReporter")
	}
	if err := tr.TeardownError(); err == nil || !strings.Contains(err.Error(), "HANG") {
		t.Fatalf("TeardownError() = %v, want an error naming provider HANG", err)
	}
}

// --- panic recovery during teardown (resilience fix 2) -------------------

// TestPipeline_TeardownPanic_DoesNotCrashRestStillTornDownLIFO proves a
// panicking Teardown is recovered instead of unwinding the lifecycle
// goroutine: the process does not crash, the other providers still tear
// down LIFO, Done() resolves, and the panic is surfaced as an error.
func TestPipeline_TeardownPanic_DoesNotCrashRestStillTornDownLIFO(t *testing.T) {
	var teardownOrder []string
	x := &fakeProvider{name: "X", teardownRec: &teardownOrder}
	panicker := &fakeProvider{name: "PANIC", teardownRec: &teardownOrder, teardownPanic: "boom"}
	z := &fakeProvider{name: "Z", teardownRec: &teardownOrder}

	inner := newFakeInnerRun()
	p := Pipeline{
		Providers: []Provider{x, panicker, z},
		Spawn:     func(ctx context.Context) (InnerRunHandle, error) { return inner, nil },
	}
	r := p.Start(context.Background())
	deadline := time.Now().Add(testTimeout)
	for r.currentInner() == nil {
		if time.Now().After(deadline) {
			t.Fatal("inner run never became active")
		}
		time.Sleep(time.Millisecond)
	}
	inner.finish()
	// If the panic were not recovered, it would unwind the lifecycle
	// goroutine (crashing the test binary) before waitForDone could ever
	// observe Done() closing.
	waitForDone(t, r)

	if x.teardownCount() != 1 {
		t.Fatalf("X.Teardown called %d times, want 1", x.teardownCount())
	}
	if z.teardownCount() != 1 {
		t.Fatalf("Z.Teardown called %d times, want 1", z.teardownCount())
	}
	wantTeardown := []string{"Z", "PANIC", "X"}
	if !equalStrings(teardownOrder, wantTeardown) {
		t.Fatalf("teardown order = %v, want %v (a panicking Teardown must not stop the rest of LIFO)", teardownOrder, wantTeardown)
	}

	tr, ok := interface{}(r).(TeardownReporter)
	if !ok {
		t.Fatalf("Run does not implement TeardownReporter")
	}
	err := tr.TeardownError()
	if err == nil || !strings.Contains(err.Error(), "PANIC") {
		t.Fatalf("TeardownError() = %v, want an error naming provider PANIC", err)
	}
}

// --- teardown error aggregation (resilience fix 3) ------------------------

// TestPipeline_TeardownError_AggregatedAcrossAllLIFOEvenWhenMiddleFails
// proves a failing Teardown at a middle index does not stop teardown of the
// providers before or after it in LIFO order, and that the aggregated
// error is retrievable via TeardownError().
func TestPipeline_TeardownError_AggregatedAcrossAllLIFOEvenWhenMiddleFails(t *testing.T) {
	var teardownOrder []string
	failMiddle := errors.New("middle teardown failed")
	x := &fakeProvider{name: "X", teardownRec: &teardownOrder}
	mid := &fakeProvider{name: "MID", teardownRec: &teardownOrder, teardownErr: failMiddle}
	z := &fakeProvider{name: "Z", teardownRec: &teardownOrder}

	inner := newFakeInnerRun()
	p := Pipeline{
		Providers: []Provider{x, mid, z},
		Spawn:     func(ctx context.Context) (InnerRunHandle, error) { return inner, nil },
	}
	r := p.Start(context.Background())
	deadline := time.Now().Add(testTimeout)
	for r.currentInner() == nil {
		if time.Now().After(deadline) {
			t.Fatal("inner run never became active")
		}
		time.Sleep(time.Millisecond)
	}
	inner.finish()
	waitForDone(t, r)

	wantTeardown := []string{"Z", "MID", "X"}
	if !equalStrings(teardownOrder, wantTeardown) {
		t.Fatalf("teardown order = %v, want %v (a failing middle Teardown must not stop the rest of LIFO)", teardownOrder, wantTeardown)
	}

	tr, ok := interface{}(r).(TeardownReporter)
	if !ok {
		t.Fatalf("Run does not implement TeardownReporter")
	}
	err := tr.TeardownError()
	if err == nil || !errors.Is(err, failMiddle) {
		t.Fatalf("TeardownError() = %v, want wrapping %v", err, failMiddle)
	}
}

// --- helpers ---------------------------------------------------------

// currentInner exposes Run's internal inner-handle state to tests so they
// can synchronize with the lifecycle goroutine (e.g. "wait until the inner
// run is active") without a sleep-and-hope race.
func (r *Run) currentInner() InnerRunHandle {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.inner
}

// isCancelled exposes Run's internal cancelled flag to tests so they can
// deterministically wait until Cancel()'s critical section has run (instead
// of sleeping a fixed duration) when testing the cancel-forward race.
func (r *Run) isCancelled() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cancelled
}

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
