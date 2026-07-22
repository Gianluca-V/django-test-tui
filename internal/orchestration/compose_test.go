package orchestration

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeRunner is an injectable dockerRunner double that records every
// invocation (as a copy of its args) so tests can assert argv construction
// and self-clean ordering without a real Docker daemon (spec: "Provider
// logic is testable without a Docker daemon").
type fakeRunner struct {
	mu    sync.Mutex
	calls [][]string

	onInfo error
	onUp   func(ctx context.Context, args []string) error
	onDown error

	// onPs, if set, is called with the zero-based index of this ps call
	// (across the whole test) and returns the container ids `docker
	// compose ps -a -q` should report, or an error. If unset, ps calls
	// always report zero containers (no stragglers) -- matching the common
	// case where self-clean's first down already fully cleaned up.
	onPs    func(callIndex int) ([]string, error)
	psCalls int
}

func (f *fakeRunner) run(ctx context.Context, args ...string) error {
	call := append([]string{}, args...)
	f.mu.Lock()
	f.calls = append(f.calls, call)
	f.mu.Unlock()

	switch subcommand(args) {
	case "info":
		return f.onInfo
	case "up":
		if f.onUp != nil {
			return f.onUp(ctx, args)
		}
		return nil
	case "down":
		return f.onDown
	}
	return nil
}

// ps is a dockerOutputRunner double for detachedDown's poll loop.
func (f *fakeRunner) ps(ctx context.Context, args ...string) (string, error) {
	call := append([]string{}, args...)
	f.mu.Lock()
	f.calls = append(f.calls, call)
	idx := f.psCalls
	f.psCalls++
	f.mu.Unlock()

	if f.onPs == nil {
		return "", nil
	}
	ids, err := f.onPs(idx)
	if err != nil {
		return "", err
	}
	return strings.Join(ids, "\n"), nil
}

// subcommand returns the docker/compose subcommand ("info", "up", "down",
// "ps") an argv is invoking, by scanning for the first recognizable token
// -- good enough for tests where compose file/service names never collide
// with these subcommand tokens.
func subcommand(args []string) string {
	for _, a := range args {
		switch a {
		case "info", "up", "down", "ps":
			return a
		}
	}
	return ""
}

func (f *fakeRunner) callsFor(sub string) [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out [][]string
	for _, c := range f.calls {
		if subcommand(c) == sub {
			out = append(out, c)
		}
	}
	return out
}

func (f *fakeRunner) allCalls() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]string{}, f.calls...)
}

// setSelfCleanPollTimingForTest overrides the package-level
// selfCleanPollInterval and selfCleanPollMargin for the duration of a test
// (mirrors pipeline_test.go's pattern for defaultTeardownTimeout), so
// detachedDown's poll loop doesn't slow the unit-test suite down or force
// tests to wait out the real deadline. It returns a restore func.
func setSelfCleanPollTimingForTest(t *testing.T, interval, margin time.Duration) func() {
	t.Helper()
	origInterval, origMargin := selfCleanPollInterval, selfCleanPollMargin
	selfCleanPollInterval = interval
	selfCleanPollMargin = margin
	return func() {
		selfCleanPollInterval = origInterval
		selfCleanPollMargin = origMargin
	}
}

func containsArg(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}

// --- 1.2 / 1.3 / 1.4: self-clean ordering (ORPHAN-GUARANTEE) ---

func TestComposeProvider_CancelDuringUp_SelfCleans(t *testing.T) {
	restoreTiming := setSelfCleanPollTimingForTest(t, time.Millisecond, time.Second)
	defer restoreTiming()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	upStarted := make(chan struct{})
	fr := &fakeRunner{
		onUp: func(ctx context.Context, args []string) error {
			close(upStarted)
			<-ctx.Done()
			return ctx.Err()
		},
	}

	p := &ComposeProvider{NameStr: "db", ComposeFile: "docker-compose.yml", run: fr.run, psRun: fr.ps}

	errCh := make(chan error, 1)
	go func() { errCh <- p.Setup(ctx) }()

	<-upStarted
	cancel()

	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("expected Setup to return an error when cancelled mid-up")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Setup did not return after cancel")
	}

	// The default fake ps reports zero containers immediately, so
	// detachedDown's poll loop confirms cleanup after the very first down.
	downCalls := fr.callsFor("down")
	if len(downCalls) != 1 {
		t.Fatalf("expected exactly 1 self-clean down call (ps confirms empty immediately), got %d (%v)", len(downCalls), fr.allCalls())
	}
	psCalls := fr.callsFor("ps")
	if len(psCalls) != 1 {
		t.Fatalf("expected exactly 1 self-clean ps poll call, got %d (%v)", len(psCalls), fr.allCalls())
	}
}

func TestComposeProvider_UpFailsMidFlight_SelfCleans(t *testing.T) {
	restoreTiming := setSelfCleanPollTimingForTest(t, time.Millisecond, time.Second)
	defer restoreTiming()

	fr := &fakeRunner{
		onUp: func(ctx context.Context, args []string) error {
			return errors.New("pull access denied")
		},
	}
	p := &ComposeProvider{NameStr: "db", ComposeFile: "docker-compose.yml", run: fr.run, psRun: fr.ps}

	err := p.Setup(context.Background())
	if err == nil {
		t.Fatal("expected Setup to return an error when up fails")
	}

	downCalls := fr.callsFor("down")
	if len(downCalls) != 1 {
		t.Fatalf("expected exactly 1 self-clean down call (ps confirms empty immediately), got %d (%v)", len(downCalls), fr.allCalls())
	}
}

func TestComposeProvider_SuccessfulSetup_NoPrematureDown(t *testing.T) {
	fr := &fakeRunner{}
	p := &ComposeProvider{NameStr: "db", ComposeFile: "docker-compose.yml", run: fr.run}

	if err := p.Setup(context.Background()); err != nil {
		t.Fatalf("Setup() unexpected error: %v", err)
	}

	if downCalls := fr.callsFor("down"); len(downCalls) != 0 {
		t.Fatalf("expected NO down call on success (pipeline owns Teardown), got %d (%v)", len(downCalls), fr.allCalls())
	}
}

// --- Phase 3: remaining unit coverage ---

func TestComposeProvider_Setup_NoServiceSubset_StartsAll(t *testing.T) {
	fr := &fakeRunner{}
	p := &ComposeProvider{NameStr: "db", ComposeFile: "docker-compose.yml", run: fr.run}

	if err := p.Setup(context.Background()); err != nil {
		t.Fatalf("Setup() unexpected error: %v", err)
	}

	upCalls := fr.callsFor("up")
	if len(upCalls) != 1 {
		t.Fatalf("expected exactly 1 up call, got %d", len(upCalls))
	}
	up := upCalls[0]
	if !containsArg(up, "-f") || !containsArg(up, "docker-compose.yml") {
		t.Errorf("expected -f docker-compose.yml in up argv, got %v", up)
	}
	if !containsArg(up, "-d") || !containsArg(up, "--wait") {
		t.Errorf("expected -d --wait in up argv, got %v", up)
	}
}

func TestComposeProvider_Setup_WithServiceSubset(t *testing.T) {
	fr := &fakeRunner{}
	p := &ComposeProvider{
		NameStr:     "db",
		ComposeFile: "docker-compose.yml",
		Services:    []string{"web", "redis"},
		run:         fr.run,
	}

	if err := p.Setup(context.Background()); err != nil {
		t.Fatalf("Setup() unexpected error: %v", err)
	}

	up := fr.callsFor("up")[0]
	if !containsArg(up, "web") || !containsArg(up, "redis") {
		t.Errorf("expected service subset [web redis] in up argv, got %v", up)
	}
	if containsArg(up, "worker") {
		t.Errorf("did not expect unrelated service in up argv, got %v", up)
	}
}

func TestComposeProvider_Setup_DaemonDown_NoUpAttempted(t *testing.T) {
	fr := &fakeRunner{onInfo: errors.New("cannot connect to the Docker daemon")}
	p := &ComposeProvider{NameStr: "db", ComposeFile: "docker-compose.yml", run: fr.run}

	err := p.Setup(context.Background())
	if err == nil {
		t.Fatal("expected Setup to return an error when the daemon is down")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "docker daemon") {
		t.Errorf("expected a clear 'Docker daemon not running' message, got: %v", err)
	}

	if upCalls := fr.callsFor("up"); len(upCalls) != 0 {
		t.Fatalf("expected NO up call when daemon is down, got %d (%v)", len(upCalls), fr.allCalls())
	}
	if downCalls := fr.callsFor("down"); len(downCalls) != 0 {
		t.Fatalf("expected NO down call when daemon is down (nothing to clean), got %d (%v)", len(downCalls), fr.allCalls())
	}
}

func TestComposeProvider_Teardown_RunsDownWithTimeout(t *testing.T) {
	fr := &fakeRunner{}
	p := &ComposeProvider{NameStr: "db", ComposeFile: "docker-compose.yml", run: fr.run}

	if err := p.Teardown(context.Background()); err != nil {
		t.Fatalf("Teardown() unexpected error: %v", err)
	}

	downCalls := fr.callsFor("down")
	if len(downCalls) != 1 {
		t.Fatalf("expected exactly 1 down call, got %d", len(downCalls))
	}
	down := downCalls[0]
	if !containsArg(down, "-f") || !containsArg(down, "docker-compose.yml") {
		t.Errorf("expected -f docker-compose.yml in down argv, got %v", down)
	}
	if !containsArg(down, "--timeout") || !containsArg(down, "20") {
		t.Errorf("expected default --timeout 20 in down argv, got %v", down)
	}
}

func TestComposeProvider_Teardown_CustomDownTimeout(t *testing.T) {
	fr := &fakeRunner{}
	p := &ComposeProvider{NameStr: "db", ComposeFile: "docker-compose.yml", DownTimeout: 5 * time.Second, run: fr.run}

	if err := p.Teardown(context.Background()); err != nil {
		t.Fatalf("Teardown() unexpected error: %v", err)
	}

	down := fr.callsFor("down")[0]
	if !containsArg(down, "--timeout") || !containsArg(down, "5") {
		t.Errorf("expected --timeout 5 in down argv, got %v", down)
	}
}

func TestComposeProvider_Setup_WithProject(t *testing.T) {
	fr := &fakeRunner{}
	p := &ComposeProvider{NameStr: "db", ComposeFile: "docker-compose.yml", Project: "myproj", run: fr.run}

	if err := p.Setup(context.Background()); err != nil {
		t.Fatalf("Setup() unexpected error: %v", err)
	}

	up := fr.callsFor("up")[0]
	if !containsArg(up, "-p") || !containsArg(up, "myproj") {
		t.Errorf("expected -p myproj in up argv, got %v", up)
	}
}

// --- Resilience fixes: self-clean error surfacing, bounded polling,
// default wait-timeout backstop ---

// TestComposeProvider_SelfClean_DownFailure_SurfacesInSetupError proves
// fix #1: a failing self-clean `down` must never be swallowed -- it must
// be distinguishable in Setup's returned error from a plain clean failure.
func TestComposeProvider_SelfClean_DownFailure_SurfacesInSetupError(t *testing.T) {
	restoreTiming := setSelfCleanPollTimingForTest(t, time.Millisecond, 20*time.Millisecond)
	defer restoreTiming()

	fr := &fakeRunner{
		onUp: func(ctx context.Context, args []string) error {
			return errors.New("pull access denied")
		},
		onDown: errors.New("cannot connect to the Docker daemon"),
		// ps always reports a straggler present -- down never confirmed
		// clean, so the poll loop must eventually give up at the deadline.
		onPs: func(callIndex int) ([]string, error) {
			return []string{"deadbeef"}, nil
		},
	}
	p := &ComposeProvider{NameStr: "db", ComposeFile: "docker-compose.yml", DownTimeout: 5 * time.Millisecond, run: fr.run, psRun: fr.ps}

	err := p.Setup(context.Background())
	if err == nil {
		t.Fatal("expected Setup to return an error when up fails")
	}
	lower := strings.ToLower(err.Error())
	if !strings.Contains(lower, "self-clean") || !strings.Contains(lower, "leak") {
		t.Fatalf("expected Setup's error to mention self-clean failure and possible leak, got: %v", err)
	}
	if !strings.Contains(lower, "cannot connect to the docker daemon") {
		t.Fatalf("expected the underlying down error to be wrapped in, got: %v", err)
	}
}

// TestComposeProvider_SelfClean_PollsUntilEmpty proves fix #2: detachedDown
// re-issues `down` when `ps` still reports a straggler, and stops as soon
// as `ps` reports zero containers, instead of a fixed attempt count.
func TestComposeProvider_SelfClean_PollsUntilEmpty(t *testing.T) {
	restoreTiming := setSelfCleanPollTimingForTest(t, time.Millisecond, 5*time.Second)
	defer restoreTiming()

	fr := &fakeRunner{
		onUp: func(ctx context.Context, args []string) error {
			return errors.New("pull access denied")
		},
		onPs: func(callIndex int) ([]string, error) {
			if callIndex == 0 {
				// A straggler landed after the first down.
				return []string{"deadbeef"}, nil
			}
			return nil, nil
		},
	}
	p := &ComposeProvider{NameStr: "db", ComposeFile: "docker-compose.yml", run: fr.run, psRun: fr.ps}

	if err := p.Setup(context.Background()); err == nil {
		t.Fatal("expected Setup to return an error when up fails")
	}

	downCalls := fr.callsFor("down")
	if len(downCalls) != 2 {
		t.Fatalf("expected exactly 2 down calls (re-down on straggler, then stop), got %d (%v)", len(downCalls), fr.allCalls())
	}
	psCalls := fr.callsFor("ps")
	if len(psCalls) != 2 {
		t.Fatalf("expected exactly 2 ps polls, got %d (%v)", len(psCalls), fr.allCalls())
	}
	firstPs := psCalls[0]
	if !containsArg(firstPs, "ps") || !containsArg(firstPs, "-a") || !containsArg(firstPs, "-q") {
		t.Errorf("expected `ps -a -q` argv, got %v", firstPs)
	}
}

// TestComposeProvider_SelfClean_DeadlineExceeded_ReturnsLeakError proves
// that when containers never clear (ps always non-empty, down never
// errors), detachedDown gives up at its deadline instead of polling
// forever, and Setup surfaces a possible-leak error.
func TestComposeProvider_SelfClean_DeadlineExceeded_ReturnsLeakError(t *testing.T) {
	restoreTiming := setSelfCleanPollTimingForTest(t, time.Millisecond, 20*time.Millisecond)
	defer restoreTiming()

	fr := &fakeRunner{
		onUp: func(ctx context.Context, args []string) error {
			return errors.New("pull access denied")
		},
		onPs: func(callIndex int) ([]string, error) {
			return []string{"deadbeef"}, nil
		},
	}
	p := &ComposeProvider{NameStr: "db", ComposeFile: "docker-compose.yml", DownTimeout: 5 * time.Millisecond, run: fr.run, psRun: fr.ps}

	errCh := make(chan error, 1)
	go func() { errCh <- p.Setup(context.Background()) }()

	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("expected Setup to return an error")
		}
		lower := strings.ToLower(err.Error())
		if !strings.Contains(lower, "leak") && !strings.Contains(lower, "self-clean") {
			t.Fatalf("expected error to mention self-clean/leak at deadline, got: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Setup did not return within the test deadline -- poll loop did not bound itself")
	}
}

// TestComposeProvider_Setup_DefaultWaitTimeout_Applied proves fix #3: when
// WaitTimeout is unset, Setup still bounds `up --wait` with a finite
// default instead of leaving it unbounded.
func TestComposeProvider_Setup_DefaultWaitTimeout_Applied(t *testing.T) {
	fr := &fakeRunner{}
	p := &ComposeProvider{NameStr: "db", ComposeFile: "docker-compose.yml", run: fr.run}

	if err := p.Setup(context.Background()); err != nil {
		t.Fatalf("Setup() unexpected error: %v", err)
	}

	up := fr.callsFor("up")[0]
	if !containsArg(up, "--wait-timeout") {
		t.Fatalf("expected a default --wait-timeout to be applied, got %v", up)
	}
	want := strconv.Itoa(int(defaultWaitTimeout.Seconds()))
	if !containsArg(up, want) {
		t.Errorf("expected default --wait-timeout value %s, got %v", want, up)
	}
}

// TestComposeProvider_Setup_CustomWaitTimeout_Preserved proves the default
// backstop does not override an explicitly configured WaitTimeout.
func TestComposeProvider_Setup_CustomWaitTimeout_Preserved(t *testing.T) {
	fr := &fakeRunner{}
	p := &ComposeProvider{NameStr: "db", ComposeFile: "docker-compose.yml", WaitTimeout: 5 * time.Second, run: fr.run}

	if err := p.Setup(context.Background()); err != nil {
		t.Fatalf("Setup() unexpected error: %v", err)
	}

	up := fr.callsFor("up")[0]
	if !containsArg(up, "--wait-timeout") || !containsArg(up, "5") {
		t.Errorf("expected custom --wait-timeout 5, got %v", up)
	}
}

func TestComposeProvider_ImplementsProvider(t *testing.T) {
	var _ Provider = (*ComposeProvider)(nil)
}
