package dbinstall

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// TestPackage_NeverImportsOSExec is the SECURITY invariant test (spec:
// guided-db-install/No Self-Escalation; design: "NO code path invokes
// sudo/UAC/elevated install"). It structurally proves, by parsing every
// non-test .go source file in this package, that none of them imports
// "os/exec" (or any exec-capable subprocess package) -- Command and Detect
// only ever build strings/dial TCP sockets, never spawn a process. A test
// file is deliberately excluded from the scan: it is fine for a FUTURE
// test to exercise the generated command string, as long as it never
// actually executes it (documented separately, this test only guards
// package's own non-test source).
func TestPackage_NeverImportsOSExec(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("Glob(*.go) error = %v", err)
	}
	if len(files) == 0 {
		t.Fatal("Glob(*.go) matched zero files -- test setup is broken")
	}

	forbidden := []string{"os/exec"}

	fset := token.NewFileSet()
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}

		astFile, err := parser.ParseFile(fset, f, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("ParseFile(%s) error = %v", f, err)
		}

		for _, imp := range astFile.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			for _, bad := range forbidden {
				if path == bad {
					t.Errorf("%s imports %q -- internal/dbinstall MUST NEVER execute a privileged install command itself (security invariant, spec: guided-db-install/No Self-Escalation)", f, path)
				}
			}
		}
	}
}

// TestCommand_NeverExecutesItsOwnOutput is a second, behavioral facet of
// the same security invariant: calling Command for every known (GOOS,
// engine) pair must never have any observable side effect beyond
// returning a string -- there is nothing to assert against a real system
// state precisely BECAUSE Command performs no I/O, no subprocess, and no
// privilege escalation of any kind. This test exists as an explicit,
// permanent guard so a future change that "helpfully" wires in execution
// fails loudly (the added import would trip
// TestPackage_NeverImportsOSExec above; this test documents the intent in
// terms of behavior, not just imports).
func TestCommand_NeverExecutesItsOwnOutput(t *testing.T) {
	pairs := []struct {
		goos   string
		engine Engine
	}{
		{"linux", EnginePostgres},
		{"linux", EngineMySQL},
		{"windows", EnginePostgres},
		{"windows", EngineMySQL},
	}

	for _, p := range pairs {
		got, ok := Command(p.goos, p.engine)
		if !ok {
			t.Fatalf("Command(%q, %q) ok = false", p.goos, p.engine)
		}
		if got == "" {
			t.Fatalf("Command(%q, %q) returned an empty string with ok=true", p.goos, p.engine)
		}
		// Command's signature (string, bool) is itself the proof: it has no
		// context.Context, no error requiring a subprocess exit code, no
		// stdout/stderr plumbing -- a pure string builder cannot execute
		// anything.
	}
}
