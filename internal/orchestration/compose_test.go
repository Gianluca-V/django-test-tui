package orchestration

import (
	"context"
	"errors"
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

// subcommand returns the docker/compose subcommand ("info", "up", "down") an
// argv is invoking, by scanning for the first recognizable token -- good
// enough for tests where compose file/service names never collide with
// these subcommand tokens.
func subcommand(args []string) string {
	for _, a := range args {
		switch a {
		case "info", "up", "down":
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

// setSelfCleanRetryDelayForTest overrides the package-level
// selfCleanRetryDelay for the duration of a test (mirrors pipeline_test.go's
// pattern for defaultTeardownTimeout), so self-clean's real second `down`
// attempt doesn't slow the unit-test suite down. It returns a restore func.
func setSelfCleanRetryDelayForTest(t *testing.T, d time.Duration) func() {
	t.Helper()
	orig := selfCleanRetryDelay
	selfCleanRetryDelay = d
	return func() { selfCleanRetryDelay = orig }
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
	restoreRetryDelay := setSelfCleanRetryDelayForTest(t, time.Millisecond)
	defer restoreRetryDelay()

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

	p := &ComposeProvider{NameStr: "db", ComposeFile: "docker-compose.yml", run: fr.run}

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

	// detachedDown retries once (selfCleanRetryDelay apart) to close the
	// daemon-side straggler race documented on selfCleanRetryDelay -- so
	// self-clean issues two down attempts, not one.
	downCalls := fr.callsFor("down")
	if len(downCalls) != 2 {
		t.Fatalf("expected exactly 2 self-clean down calls (retry), got %d (%v)", len(downCalls), fr.allCalls())
	}
}

func TestComposeProvider_UpFailsMidFlight_SelfCleans(t *testing.T) {
	restoreRetryDelay := setSelfCleanRetryDelayForTest(t, time.Millisecond)
	defer restoreRetryDelay()

	fr := &fakeRunner{
		onUp: func(ctx context.Context, args []string) error {
			return errors.New("pull access denied")
		},
	}
	p := &ComposeProvider{NameStr: "db", ComposeFile: "docker-compose.yml", run: fr.run}

	err := p.Setup(context.Background())
	if err == nil {
		t.Fatal("expected Setup to return an error when up fails")
	}

	downCalls := fr.callsFor("down")
	if len(downCalls) != 2 {
		t.Fatalf("expected exactly 2 self-clean down calls (retry), got %d (%v)", len(downCalls), fr.allCalls())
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

func TestComposeProvider_ImplementsProvider(t *testing.T) {
	var _ Provider = (*ComposeProvider)(nil)
}
