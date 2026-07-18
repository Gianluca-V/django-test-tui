package persistence

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite driver, registers "sqlite"
)

// schema is applied on every Open -- CREATE TABLE/INDEX IF NOT EXISTS make
// it idempotent, so re-opening an already-initialized file (every normal
// startup after the first) never fails and never re-migrates (design task
// 2.1: "schema mirrors run_end counters 1:1").
const schema = `
CREATE TABLE IF NOT EXISTS runs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	started_at INTEGER NOT NULL,
	duration_ms INTEGER NOT NULL,
	selection TEXT NOT NULL,
	env_profile TEXT NOT NULL,
	passed INTEGER NOT NULL,
	failed INTEGER NOT NULL,
	errored INTEGER NOT NULL,
	skipped INTEGER NOT NULL,
	expected_failures INTEGER NOT NULL,
	unexpected_successes INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS test_results (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	run_id INTEGER NOT NULL REFERENCES runs(id),
	node_id TEXT NOT NULL,
	outcome TEXT NOT NULL,
	duration_ms INTEGER NOT NULL,
	traceback TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_test_results_run_id ON test_results(run_id);
`

const runColumns = "id, started_at, duration_ms, selection, env_profile, passed, failed, errored, skipped, expected_failures, unexpected_successes"

// SQLiteStore is the production Store implementation, backed by a local
// SQLite file via the pure-Go modernc.org/sqlite driver (no CGO -- see
// package doc).
type SQLiteStore struct {
	db    *sql.DB
	clock Clock
}

// Open opens (auto-creating, including any missing parent directories)
// the SQLite file at path and ensures the schema exists. clock is used to
// stamp a RunRecord's StartedAt when the caller leaves it zero-valued; a
// nil clock defaults to time.Now.
func Open(path string, clock Clock) (*SQLiteStore, error) {
	if clock == nil {
		clock = time.Now
	}
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("persistence: create %s: %w", dir, err)
		}
	}

	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("persistence: open %s: %w", path, err)
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("persistence: ping %s: %w", path, err)
	}

	s := &SQLiteStore{db: db, clock: clock}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("persistence: init schema: %w", err)
	}
	return s, nil
}

// Close closes the underlying database connection.
func (s *SQLiteStore) Close() error { return s.db.Close() }

// SaveRun implements Store.
func (s *SQLiteStore) SaveRun(rec RunRecord) (int64, error) {
	startedAt := rec.StartedAt
	if startedAt.IsZero() {
		startedAt = s.clock()
	}
	selJSON, err := json.Marshal(rec.Selection)
	if err != nil {
		return 0, fmt.Errorf("persistence: marshal selection: %w", err)
	}

	tx, err := s.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("persistence: begin tx: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op once Commit succeeds

	res, err := tx.Exec(
		`INSERT INTO runs (started_at, duration_ms, selection, env_profile, passed, failed, errored, skipped, expected_failures, unexpected_successes)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		startedAt.UnixMilli(), rec.DurationMs, string(selJSON), rec.EnvProfile,
		rec.Passed, rec.Failed, rec.Errored, rec.Skipped, rec.ExpectedFailures, rec.UnexpectedSuccesses,
	)
	if err != nil {
		return 0, fmt.Errorf("persistence: insert run: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("persistence: run id: %w", err)
	}

	for _, tr := range rec.TestResults {
		if _, err := tx.Exec(
			`INSERT INTO test_results (run_id, node_id, outcome, duration_ms, traceback) VALUES (?, ?, ?, ?, ?)`,
			id, tr.NodeID, tr.Outcome, tr.DurationMs, tr.Traceback,
		); err != nil {
			return 0, fmt.Errorf("persistence: insert test_result: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("persistence: commit: %w", err)
	}
	return id, nil
}

// ListRuns implements Store.
func (s *SQLiteStore) ListRuns() ([]RunSummary, error) {
	rows, err := s.db.Query(`SELECT ` + runColumns + ` FROM runs ORDER BY started_at DESC, id DESC`)
	if err != nil {
		return nil, fmt.Errorf("persistence: list runs: %w", err)
	}
	defer rows.Close()

	var out []RunSummary
	for rows.Next() {
		sum, err := scanRunSummary(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sum)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("persistence: list runs: %w", err)
	}
	return out, nil
}

// GetRun implements Store.
func (s *SQLiteStore) GetRun(id int64) (RunDetail, bool, error) {
	row := s.db.QueryRow(`SELECT `+runColumns+` FROM runs WHERE id = ?`, id)
	sum, err := scanRunSummary(row)
	if errors.Is(err, sql.ErrNoRows) {
		return RunDetail{}, false, nil
	}
	if err != nil {
		return RunDetail{}, false, fmt.Errorf("persistence: get run: %w", err)
	}

	rows, err := s.db.Query(`SELECT node_id, outcome, duration_ms, traceback FROM test_results WHERE run_id = ? ORDER BY id ASC`, id)
	if err != nil {
		return RunDetail{}, false, fmt.Errorf("persistence: get run test_results: %w", err)
	}
	defer rows.Close()

	var results []TestResultRecord
	for rows.Next() {
		var tr TestResultRecord
		if err := rows.Scan(&tr.NodeID, &tr.Outcome, &tr.DurationMs, &tr.Traceback); err != nil {
			return RunDetail{}, false, fmt.Errorf("persistence: scan test_result: %w", err)
		}
		results = append(results, tr)
	}
	if err := rows.Err(); err != nil {
		return RunDetail{}, false, fmt.Errorf("persistence: get run test_results: %w", err)
	}

	return RunDetail{RunSummary: sum, TestResults: results}, true, nil
}

// rowScanner is satisfied by both *sql.Row and *sql.Rows -- scanRunSummary
// works against either, since GetRun's single-row lookup and ListRuns'
// multi-row iteration otherwise share identical column scanning.
type rowScanner interface {
	Scan(dest ...any) error
}

func scanRunSummary(r rowScanner) (RunSummary, error) {
	var sum RunSummary
	var startedAtMs int64
	var selJSON string
	if err := r.Scan(
		&sum.ID, &startedAtMs, &sum.DurationMs, &selJSON, &sum.EnvProfile,
		&sum.Passed, &sum.Failed, &sum.Errored, &sum.Skipped, &sum.ExpectedFailures, &sum.UnexpectedSuccesses,
	); err != nil {
		return RunSummary{}, err
	}
	sum.StartedAt = time.UnixMilli(startedAtMs).UTC()
	if err := json.Unmarshal([]byte(selJSON), &sum.Selection); err != nil {
		return RunSummary{}, fmt.Errorf("persistence: unmarshal selection: %w", err)
	}
	return sum, nil
}
