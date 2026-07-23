package dbinstall

import "testing"

// TestCommand_KnownGOOSAndEngine_ReturnsExactString asserts the EXACT
// per-OS privileged install command string for every currently-supported
// (GOOS, engine) pair (spec: guided-db-install, "Absent + flag on --
// confirm then correct command per OS" / "-- Windows command"; design:
// "per-OS command TABLE keyed by GOOS+engine returning the EXACT string").
// This package NEVER installs anything -- Command only builds a string for
// the caller to display (see the package doc comment's security
// invariant).
func TestCommand_KnownGOOSAndEngine_ReturnsExactString(t *testing.T) {
	tests := []struct {
		name   string
		goos   string
		engine Engine
		want   string
	}{
		{"linux postgres", "linux", EnginePostgres, "sudo apt-get install -y postgresql"},
		{"linux mysql", "linux", EngineMySQL, "sudo apt-get install -y mysql-server"},
		{"windows postgres", "windows", EnginePostgres, "choco install postgresql -y"},
		{"windows mysql", "windows", EngineMySQL, "choco install mysql -y"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := Command(tt.goos, tt.engine)
			if !ok {
				t.Fatalf("Command(%q, %q) ok = false, want true", tt.goos, tt.engine)
			}
			if got != tt.want {
				t.Errorf("Command(%q, %q) = %q, want %q", tt.goos, tt.engine, got, tt.want)
			}
		})
	}
}

// TestCommand_UnknownGOOSOrEngine_ReturnsNotOK covers the defensive miss
// path: an unsupported GOOS (e.g. "darwin" -- explicitly out of scope, see
// spec: "Out of Scope -- macOS support") or an unknown engine string must
// never panic or synthesize a guessed command.
func TestCommand_UnknownGOOSOrEngine_ReturnsNotOK(t *testing.T) {
	tests := []struct {
		name   string
		goos   string
		engine Engine
	}{
		{"unsupported goos darwin", "darwin", EnginePostgres},
		{"unknown engine on linux", "linux", Engine("sqlite")},
		{"empty goos", "", EnginePostgres},
		{"empty engine", "linux", Engine("")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := Command(tt.goos, tt.engine)
			if ok {
				t.Fatalf("Command(%q, %q) ok = true, want false (got %q)", tt.goos, tt.engine, got)
			}
			if got != "" {
				t.Errorf("Command(%q, %q) = %q, want empty string when ok=false", tt.goos, tt.engine, got)
			}
		})
	}
}
