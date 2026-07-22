package orchestration

import (
	"context"
	"errors"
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

	mu            sync.Mutex
	setupRec      *[]string
	teardownRec   *[]string
	teardownCalls int32
}

func (f *fakeProvider) Name() string { return f.name }

func (f *fakeProvider) Setup(ctx context.Context) error {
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

func (f *fakeProvider) Teardown(ctx context.Context) error {
	atomic.AddInt32(&f.teardownCalls, 1)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.teardownRec != nil {
		*f.teardownRec = append(*f.teardownRec, f.name)
	}
	return nil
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

	// Let setup+spawn happen, then finish the inner run to trigger teardown.
	time.Sleep(20 * time.Millisecond)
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

	// Give A time to finish setup and B time to start (but not finish).
	time.Sleep(50 * time.Millisecond)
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
	a := &fakeProvider{name: "A"}
	b := &fakeProvider{name: "B", setupDelay: 300 * time.Millisecond}
	p := Pipeline{
		Providers: []Provider{a, b},
		Spawn:     func(ctx context.Context) (InnerRunHandle, error) { return newFakeInnerRun(), nil },
	}
	r := p.Start(context.Background())
	time.Sleep(50 * time.Millisecond)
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
	// Give Cancel() a moment to run past its inner==nil check before Spawn
	// returns, to actually exercise the race window.
	time.Sleep(20 * time.Millisecond)
	close(releaseSpawn)

	deadline := time.Now().Add(testTimeout)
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

// --- helpers ---------------------------------------------------------

// currentInner exposes Run's internal inner-handle state to tests so they
// can synchronize with the lifecycle goroutine (e.g. "wait until the inner
// run is active") without a sleep-and-hope race.
func (r *Run) currentInner() InnerRunHandle {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.inner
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
