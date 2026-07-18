package ui

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/persistence"
	"github.com/gianluca-v/django-test-tui/internal/ui/runscreen"
)

// historyLoadedMsg is the terminal message produced by loadHistoryCmd:
// the full run list (order as returned by persistence.Store.ListRuns --
// newest first), or an error describing why loading failed.
type historyLoadedMsg struct {
	runs []persistence.RunSummary
	err  error
}

// loadHistoryCmd loads the persisted run list as a tea.Cmd -- querying
// SQLite is real filesystem I/O, so it must never run inline inside
// Update, per the bubbletea-tui skill's hard rule on long-running work.
func loadHistoryCmd(store persistence.Store) tea.Cmd {
	return func() tea.Msg {
		runs, err := store.ListRuns()
		return historyLoadedMsg{runs: runs, err: err}
	}
}

// historyDetailLoadedMsg is the terminal message produced by
// loadHistoryDetailCmd: one run's full detail (summary + per-test
// results), whether it was found, or an error.
type historyDetailLoadedMsg struct {
	detail persistence.RunDetail
	ok     bool
	err    error
}

// loadHistoryDetailCmd loads one run's detail as a tea.Cmd.
func loadHistoryDetailCmd(store persistence.Store, id int64) tea.Cmd {
	return func() tea.Msg {
		detail, ok, err := store.GetRun(id)
		return historyDetailLoadedMsg{detail: detail, ok: ok, err: err}
	}
}

// runSavedMsg is produced by saveRunCmd once a completed primary run has
// been persisted (or failed to persist). A save failure is only ever
// surfaced as a note on the run screen -- it must never crash the TUI,
// since persistence is additive to the live run result the user already
// saw, not required for the run itself to have succeeded.
type runSavedMsg struct {
	err error
}

// saveRunCmd persists rec as a tea.Cmd -- writing to SQLite is real
// filesystem I/O, so it must never run inline inside Update.
func saveRunCmd(store persistence.Store, rec persistence.RunRecord) tea.Cmd {
	return func() tea.Msg {
		_, err := store.SaveRun(rec)
		return runSavedMsg{err: err}
	}
}

// buildRunRecord assembles a persistence.RunRecord from a just-completed
// run screen's final state (see design: "runs table... mirrors run_end
// counters 1:1" and "test_results(id,run_id FK,node_id,outcome,
// duration_ms,traceback)"). envProfile is always "" in this phase --
// environment profiles are Phase 3 scope (internal/environment does not
// exist yet); the schema column already exists for that future use.
func buildRunRecord(selection []string, startedAt time.Time, durationMs int64, rs runscreen.Model) persistence.RunRecord {
	rows := rs.Rows()
	results := make([]persistence.TestResultRecord, 0, len(rows))
	for _, row := range rows {
		detail, _ := rs.Detail(row.ID)
		results = append(results, persistence.TestResultRecord{
			NodeID:     row.ID,
			Outcome:    row.Status.Label(),
			DurationMs: row.DurationMs,
			Traceback:  detail.Traceback,
		})
	}

	counts := rs.Counts()
	return persistence.RunRecord{
		StartedAt:           startedAt,
		DurationMs:          durationMs,
		Selection:           selection,
		EnvProfile:          "",
		Passed:              counts.Passed,
		Failed:              counts.Failed,
		Errored:             counts.Errored,
		Skipped:             counts.Skipped,
		ExpectedFailures:    counts.ExpectedFailures,
		UnexpectedSuccesses: counts.UnexpectedSuccesses,
		TestResults:         results,
	}
}
