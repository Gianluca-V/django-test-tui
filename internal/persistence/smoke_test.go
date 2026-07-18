package persistence

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestSQLiteStore_Smoke_HistorySurvivesRestart is the design-mandated
// cross-platform smoke test (see design: "internal/persistence (smoke) |
// real on-disk SQLite file, cross-platform"): it closes the store and
// re-opens a brand-new *SQLiteStore against the same on-disk file --
// simulating the TUI restarting -- and proves the previously-saved run
// (including its per-test detail) is still there, read back through a
// completely fresh connection. Uses the real modernc.org/sqlite pure-Go
// driver (no CGO, no external DB server) on whichever OS this runs on.
func TestSQLiteStore_Smoke_HistorySurvivesRestart(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real on-disk SQLite smoke test in -short mode")
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "history.db")

	first, err := Open(path, fixedClock(time.Date(2026, 7, 18, 12, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatalf("Open() (first session) error = %v", err)
	}

	rec := RunRecord{
		StartedAt:           time.Date(2026, 7, 18, 12, 0, 0, 0, time.UTC),
		DurationMs:          1500,
		Selection:           []string{"app1.tests.FooTest"},
		EnvProfile:          "default",
		Passed:              1,
		Failed:              1,
		Errored:             0,
		Skipped:             0,
		ExpectedFailures:    0,
		UnexpectedSuccesses: 0,
		TestResults: []TestResultRecord{
			{NodeID: "app1.tests.FooTest.test_a", Outcome: "PASS", DurationMs: 5},
			{NodeID: "app1.tests.FooTest.test_b", Outcome: "FAIL", DurationMs: 9, Traceback: "boom"},
		},
	}
	id, err := first.SaveRun(rec)
	if err != nil {
		t.Fatalf("SaveRun() (first session) error = %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("Close() (first session) error = %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("os.Stat(%s) error = %v, want the SQLite file to exist on disk after Close", path, err)
	}
	if info.Size() == 0 {
		t.Fatalf("the SQLite file at %s is empty after a saved run", path)
	}

	// "Restart": a brand-new store instance against the same path, with no
	// state carried over in memory from the first session.
	second, err := Open(path, time.Now)
	if err != nil {
		t.Fatalf("Open() (second session, simulating restart) error = %v", err)
	}
	defer second.Close()

	runs, err := second.ListRuns()
	if err != nil {
		t.Fatalf("ListRuns() (second session) error = %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("ListRuns() (second session) len = %d, want 1", len(runs))
	}
	if runs[0].ID != id || runs[0].Passed != 1 || runs[0].Failed != 1 {
		t.Errorf("runs[0] (second session) = %+v, want id %d, Passed:1, Failed:1", runs[0], id)
	}

	detail, ok, err := second.GetRun(id)
	if err != nil {
		t.Fatalf("GetRun() (second session) error = %v", err)
	}
	if !ok {
		t.Fatalf("GetRun() (second session) ok = false, want true")
	}
	if len(detail.TestResults) != 2 {
		t.Fatalf("TestResults (second session) len = %d, want 2", len(detail.TestResults))
	}
	if detail.TestResults[1].Traceback != "boom" {
		t.Errorf("TestResults[1].Traceback (second session) = %q, want %q", detail.TestResults[1].Traceback, "boom")
	}
}
