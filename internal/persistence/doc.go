// Package persistence stores completed test runs (and their per-test
// detail) in a local SQLite file via modernc.org/sqlite -- a pure-Go
// driver, so the binary stays fully cross-platform and CGO-free (see
// design: "SQLite persistence... via modernc.org/sqlite (pure-Go, no
// CGO)"). The database file lives outside the target Django project (see
// design's Migration/Rollout: "No target-project mutation ever") and is
// auto-created on first use and freely deletable to reset history.
//
// Store is the interface internal/ui depends on -- never the concrete
// *SQLiteStore -- matching the design's package dependency rule ("UI
// depends on interfaces, not concretes"); tests use a fake Store.
package persistence
