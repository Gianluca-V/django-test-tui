package runner

import (
	"sync"
	"time"
)

// fallbackStartupTimeout is fallback trigger (b)'s window: the process is
// still running but no run_start has arrived within this long (see design:
// "Fallback triggers" -> "Startup timeout"). It is a package-level var
// (rather than a const) so tests can shrink it via
// setFallbackStartupTimeoutForTest instead of waiting a real 10 seconds per
// test case.
var (
	fallbackStartupTimeoutMu sync.Mutex
	fallbackStartupTimeout   = 10 * time.Second
)

func currentFallbackStartupTimeout() time.Duration {
	fallbackStartupTimeoutMu.Lock()
	defer fallbackStartupTimeoutMu.Unlock()
	return fallbackStartupTimeout
}

// setFallbackStartupTimeoutForTest overrides fallbackStartupTimeout for the
// duration of a test; the returned func restores the previous value.
func setFallbackStartupTimeoutForTest(d time.Duration) func() {
	fallbackStartupTimeoutMu.Lock()
	prev := fallbackStartupTimeout
	fallbackStartupTimeout = d
	fallbackStartupTimeoutMu.Unlock()
	return func() {
		fallbackStartupTimeoutMu.Lock()
		fallbackStartupTimeout = prev
		fallbackStartupTimeoutMu.Unlock()
	}
}
