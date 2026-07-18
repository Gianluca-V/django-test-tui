package persistence

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
)

// Path builds the SQLite file path for projectRoot under configDir --
// deterministic (same root always maps to the same path) and distinct
// per project root, so multiple Django projects on the same machine each
// get their own history file without colliding. Pure function: no I/O, no
// OS calls, trivially testable (see the go-testing skill's "pure function
// or parser -> table-driven unit test" gate).
func Path(configDir, projectRoot string) string {
	return filepath.Join(configDir, "django-test-tui", "history", projectKey(projectRoot)+".db")
}

// projectKey derives a stable, filesystem-safe key from projectRoot.
func projectKey(projectRoot string) string {
	abs, err := filepath.Abs(projectRoot)
	if err != nil {
		abs = projectRoot
	}
	sum := sha256.Sum256([]byte(filepath.ToSlash(abs)))
	return hex.EncodeToString(sum[:])[:16]
}

// UserDefaultPath returns the default SQLite file path for projectRoot,
// rooted at the OS user config directory (design: "SQLite auto-created,
// deletable... DB path under a project-local or user config location" --
// the user config directory is chosen specifically so the file lives
// outside the target Django project, matching the design's
// "No target-project mutation ever" rule). Deleting the returned path
// resets history for that project -- the file is the entire persisted
// state.
func UserDefaultPath(projectRoot string) (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("persistence: resolve user config dir: %w", err)
	}
	return Path(dir, projectRoot), nil
}
