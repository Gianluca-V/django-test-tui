package main

import (
	"time"

	"github.com/gianluca-v/django-test-tui/internal/persistence"
)

// openHistoryStore opens (auto-creating on first use) the run-history
// SQLite file for projectRoot, rooted at configDir -- see
// persistence.Path for why the file lives outside the target Django
// project (design: "No target-project mutation ever"). Split out from
// main() so it is independently unit-testable against a temp configDir,
// matching this package's existing pattern (see newInterpreterResolver).
func openHistoryStore(projectRoot, configDir string) (*persistence.SQLiteStore, error) {
	path := persistence.Path(configDir, projectRoot)
	return persistence.Open(path, time.Now)
}
