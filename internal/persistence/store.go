package persistence

import "time"

// Clock returns the current time -- injected everywhere persistence needs
// "now" so tests can supply a deterministic/stepped fake instead of
// depending on the real wall clock (design task 2.1: "Deterministic,
// injectable clock for tests"). Production callers pass time.Now.
type Clock func() time.Time

// TestResultRecord is one persisted per-test outcome, mirroring the
// design's test_results table: node_id, outcome, duration_ms, traceback.
type TestResultRecord struct {
	NodeID     string
	Outcome    string
	DurationMs int64
	Traceback  string
}

// RunRecord is the input to Store.SaveRun: everything persisted about one
// completed run. Its six outcome-counter fields mirror the pyshim
// run_end event 1:1 (see design: "runs table... mirrors run_end counters
// 1:1"). StartedAt may be left zero-valued -- SaveRun stamps it from the
// store's injected Clock in that case.
type RunRecord struct {
	StartedAt  time.Time
	DurationMs int64
	Selection  []string
	EnvProfile string

	Passed              int
	Failed              int
	Errored             int
	Skipped             int
	ExpectedFailures    int
	UnexpectedSuccesses int

	TestResults []TestResultRecord
}

// RunSummary is one row as returned by Store.ListRuns -- everything about
// a saved run except its per-test detail (kept out of the list query so
// listing many runs stays cheap).
type RunSummary struct {
	ID         int64
	StartedAt  time.Time
	DurationMs int64
	Selection  []string
	EnvProfile string

	Passed              int
	Failed              int
	Errored             int
	Skipped             int
	ExpectedFailures    int
	UnexpectedSuccesses int
}

// RunDetail is a RunSummary plus its per-test results, as returned by
// Store.GetRun.
type RunDetail struct {
	RunSummary
	TestResults []TestResultRecord
}

// Store persists completed test runs and their per-test detail.
// internal/ui depends only on this interface (design: "persistence is a
// leaf-ish package exposing an interface the ui depends on") -- *SQLiteStore
// is the concrete production implementation; ui tests use a fake.
type Store interface {
	// SaveRun persists rec and returns its assigned id.
	SaveRun(rec RunRecord) (int64, error)
	// ListRuns returns every saved run's summary, newest (by StartedAt)
	// first. Returns an empty (nil) slice, not an error, when no runs
	// have been saved yet (spec: run-history, first-run / no-DB case).
	ListRuns() ([]RunSummary, error)
	// GetRun returns the full detail for id, or ok=false if no run with
	// that id has been saved.
	GetRun(id int64) (RunDetail, bool, error)
}
