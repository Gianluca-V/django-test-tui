package persistence

import (
	"testing"
	"time"
)

func TestSQLiteStore_SaveAndGetRun_RoundTripsAllCounters(t *testing.T) {
	store := openTestStore(t, fixedClock(time.Date(2026, 7, 18, 10, 0, 0, 0, time.UTC)))

	rec := RunRecord{
		DurationMs: 4321,
		Selection:  []string{"app1.tests.FooTest.test_a", "app1.tests.FooTest.test_b"},
		EnvProfile: "default",
		// Distinct, non-zero values for every one of the six run_end
		// outcome counters -- proves the schema mirrors run_end 1:1
		// rather than only a subset of fields round-tripping correctly.
		Passed:              7,
		Failed:              2,
		Errored:             3,
		Skipped:             4,
		ExpectedFailures:    5,
		UnexpectedSuccesses: 6,
		TestResults: []TestResultRecord{
			{NodeID: "app1.tests.FooTest.test_a", Outcome: "PASS", DurationMs: 12, Traceback: ""},
			{NodeID: "app1.tests.FooTest.test_b", Outcome: "FAIL", DurationMs: 34, Traceback: "AssertionError: boom"},
		},
	}
	rec.StartedAt = time.Date(2026, 7, 18, 9, 30, 0, 0, time.UTC)

	id, err := store.SaveRun(rec)
	if err != nil {
		t.Fatalf("SaveRun() error = %v", err)
	}
	if id <= 0 {
		t.Fatalf("SaveRun() id = %d, want positive id", id)
	}

	got, ok, err := store.GetRun(id)
	if err != nil {
		t.Fatalf("GetRun() error = %v", err)
	}
	if !ok {
		t.Fatalf("GetRun() ok = false, want true for id %d", id)
	}

	if !got.StartedAt.Equal(rec.StartedAt) {
		t.Errorf("StartedAt = %v, want %v", got.StartedAt, rec.StartedAt)
	}
	if got.DurationMs != rec.DurationMs {
		t.Errorf("DurationMs = %d, want %d", got.DurationMs, rec.DurationMs)
	}
	if len(got.Selection) != 2 || got.Selection[0] != rec.Selection[0] || got.Selection[1] != rec.Selection[1] {
		t.Errorf("Selection = %v, want %v", got.Selection, rec.Selection)
	}
	if got.EnvProfile != rec.EnvProfile {
		t.Errorf("EnvProfile = %q, want %q", got.EnvProfile, rec.EnvProfile)
	}
	if got.Passed != 7 || got.Failed != 2 || got.Errored != 3 || got.Skipped != 4 ||
		got.ExpectedFailures != 5 || got.UnexpectedSuccesses != 6 {
		t.Errorf("counters = %+v, want Passed:7 Failed:2 Errored:3 Skipped:4 ExpectedFailures:5 UnexpectedSuccesses:6", got.RunSummary)
	}

	if len(got.TestResults) != 2 {
		t.Fatalf("TestResults len = %d, want 2", len(got.TestResults))
	}
	if got.TestResults[0].NodeID != "app1.tests.FooTest.test_a" || got.TestResults[0].Outcome != "PASS" || got.TestResults[0].DurationMs != 12 {
		t.Errorf("TestResults[0] = %+v, want NodeID=app1.tests.FooTest.test_a Outcome=PASS DurationMs=12", got.TestResults[0])
	}
	if got.TestResults[1].NodeID != "app1.tests.FooTest.test_b" || got.TestResults[1].Outcome != "FAIL" || got.TestResults[1].Traceback != "AssertionError: boom" {
		t.Errorf("TestResults[1] = %+v, want NodeID=app1.tests.FooTest.test_b Outcome=FAIL Traceback=AssertionError: boom", got.TestResults[1])
	}
}

func TestSQLiteStore_ListRuns_NewestFirst(t *testing.T) {
	store := openTestStore(t, time.Now)

	times := []time.Time{
		time.Date(2026, 7, 18, 9, 0, 0, 0, time.UTC),
		time.Date(2026, 7, 18, 10, 0, 0, 0, time.UTC),
		time.Date(2026, 7, 18, 11, 0, 0, 0, time.UTC),
	}
	var ids []int64
	for i, ts := range times {
		id, err := store.SaveRun(RunRecord{StartedAt: ts, Passed: i + 1})
		if err != nil {
			t.Fatalf("SaveRun() error = %v", err)
		}
		ids = append(ids, id)
	}

	runs, err := store.ListRuns()
	if err != nil {
		t.Fatalf("ListRuns() error = %v", err)
	}
	if len(runs) != 3 {
		t.Fatalf("ListRuns() len = %d, want 3", len(runs))
	}
	// Newest (11:00, Passed:3) first, oldest (9:00, Passed:1) last.
	if runs[0].ID != ids[2] || runs[0].Passed != 3 {
		t.Errorf("runs[0] = %+v, want the 11:00 run (id %d, Passed:3)", runs[0], ids[2])
	}
	if runs[1].ID != ids[1] || runs[1].Passed != 2 {
		t.Errorf("runs[1] = %+v, want the 10:00 run (id %d, Passed:2)", runs[1], ids[1])
	}
	if runs[2].ID != ids[0] || runs[2].Passed != 1 {
		t.Errorf("runs[2] = %+v, want the 9:00 run (id %d, Passed:1)", runs[2], ids[0])
	}
}

func TestSQLiteStore_ListRuns_EmptyDBReturnsEmptyNotError(t *testing.T) {
	store := openTestStore(t, time.Now)

	runs, err := store.ListRuns()
	if err != nil {
		t.Fatalf("ListRuns() error = %v", err)
	}
	if len(runs) != 0 {
		t.Fatalf("ListRuns() len = %d, want 0 for a fresh store (first-run, no history yet)", len(runs))
	}
}

func TestSQLiteStore_GetRun_UnknownIDReturnsFalseNotError(t *testing.T) {
	store := openTestStore(t, time.Now)

	_, ok, err := store.GetRun(999)
	if err != nil {
		t.Fatalf("GetRun() error = %v", err)
	}
	if ok {
		t.Fatalf("GetRun(999) ok = true, want false for a never-saved id")
	}
}

func TestSQLiteStore_SaveRun_DefaultsStartedAtFromInjectedClock(t *testing.T) {
	fixed := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	store := openTestStore(t, fixedClock(fixed))

	// StartedAt deliberately left zero-valued -- the store must stamp it
	// from the injected clock, proving the clock is genuinely wired in
	// (not just accepted and ignored).
	id, err := store.SaveRun(RunRecord{Passed: 1})
	if err != nil {
		t.Fatalf("SaveRun() error = %v", err)
	}

	got, ok, err := store.GetRun(id)
	if err != nil || !ok {
		t.Fatalf("GetRun() = _, %v, %v", ok, err)
	}
	if !got.StartedAt.Equal(fixed) {
		t.Errorf("StartedAt = %v, want injected clock value %v", got.StartedAt, fixed)
	}
}

func TestSQLiteStore_Open_IdempotentSchemaInit(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/history.db"

	s1, err := Open(path, time.Now)
	if err != nil {
		t.Fatalf("Open() first call error = %v", err)
	}
	if err := s1.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	// Re-opening the same file must not fail even though the schema
	// already exists (CREATE TABLE IF NOT EXISTS, not a one-shot
	// migration) -- this is what makes schema init safe to run on every
	// startup.
	s2, err := Open(path, time.Now)
	if err != nil {
		t.Fatalf("Open() second call error = %v", err)
	}
	defer s2.Close()

	if _, err := s2.SaveRun(RunRecord{Passed: 1}); err != nil {
		t.Fatalf("SaveRun() after re-open error = %v", err)
	}
}

func TestSQLiteStore_Open_CreatesMissingParentDirectories(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/nested/does/not/exist/history.db"

	store, err := Open(path, time.Now)
	if err != nil {
		t.Fatalf("Open() error = %v, want it to create missing parent directories", err)
	}
	defer store.Close()

	if _, err := store.SaveRun(RunRecord{Passed: 1}); err != nil {
		t.Fatalf("SaveRun() error = %v", err)
	}
}

// fixedClock returns a Clock that always returns t -- deterministic,
// injectable time for tests (see design task 2.1: "deterministic,
// injectable clock for tests").
func fixedClock(t time.Time) Clock {
	return func() time.Time { return t }
}

func openTestStore(t *testing.T, clock Clock) *SQLiteStore {
	t.Helper()
	path := t.TempDir() + "/history.db"
	store, err := Open(path, clock)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}
