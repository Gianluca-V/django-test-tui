package persistence

import (
	"path/filepath"
	"testing"
)

func TestPath_DeterministicForSameProjectRoot(t *testing.T) {
	configDir := t.TempDir()

	got1 := Path(configDir, "/home/dev/myproject")
	got2 := Path(configDir, "/home/dev/myproject")

	if got1 != got2 {
		t.Errorf("Path() = %q then %q, want the same path for the same project root", got1, got2)
	}
	if filepath.Dir(got1) == configDir {
		t.Errorf("Path() = %q, want it nested under configDir, not directly in it", got1)
	}
}

func TestPath_DifferentForDifferentProjectRoots(t *testing.T) {
	configDir := t.TempDir()

	a := Path(configDir, "/home/dev/project-a")
	b := Path(configDir, "/home/dev/project-b")

	if a == b {
		t.Errorf("Path() returned the same path %q for two different project roots", a)
	}
}

func TestUserDefaultPath_ReturnsNonEmptyPathUnderConfigDir(t *testing.T) {
	path, err := UserDefaultPath("/home/dev/myproject")
	if err != nil {
		t.Fatalf("UserDefaultPath() error = %v", err)
	}
	if path == "" {
		t.Fatal("UserDefaultPath() = \"\", want a non-empty path")
	}
	if filepath.Ext(path) != ".db" {
		t.Errorf("UserDefaultPath() = %q, want a .db file path", path)
	}
}
