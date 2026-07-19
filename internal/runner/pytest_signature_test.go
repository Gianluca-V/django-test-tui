package runner

import "testing"

// TestMatchSignature_PytestConftestImportFailure covers task 2b.4 [JD2]:
// a broken (root-level) conftest.py never reaches the pytest plugin's own
// hooks at all -- pytest aborts via ConftestImportFailure before a single
// NDJSON event is emitted, exiting non-zero (exit code 4) with the
// existing zero-events fallback trigger (a) already routing to the
// confirmation prompt (see internal/runner/run.go's triggerFallback). This
// signature exists ONLY to label that prompt distinctly instead of a
// generic "no known signature" -- confirmed against real pytest 9.1.1's
// exact stderr text (both an import error and a syntax error inside
// conftest.py produce the same "ImportError while loading conftest"
// header, regardless of the underlying exception type).
func TestMatchSignature_PytestConftestImportFailure(t *testing.T) {
	tests := []struct {
		name   string
		stderr string
	}{
		{
			name: "conftest.py raises ModuleNotFoundError on import",
			stderr: "ImportError while loading conftest 'C:\\proj\\conftest.py'.\n" +
				"conftest.py:1: in <module>\n" +
				"    import nonexistent_module\n" +
				"E   ModuleNotFoundError: No module named 'nonexistent_module'",
		},
		{
			name: "conftest.py has a syntax error",
			stderr: "ImportError while loading conftest 'C:\\proj\\conftest.py'.\n" +
				"  File \"C:\\proj\\conftest.py\", line 1\n" +
				"    def broken(:\n" +
				"               ^\n" +
				"E   SyntaxError: invalid syntax",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := MatchSignature([]byte(tt.stderr)); got != "pytest conftest.py import failure" {
				t.Fatalf("MatchSignature(%q) = %q, want %q", tt.stderr, got, "pytest conftest.py import failure")
			}
		})
	}
}

// TestMatchSignature_PytestConftestImportFailure_DoesNotShadowDjangoSignatures
// proves the new pytest pattern is additive -- it does not accidentally
// match (or get matched ahead of) the pre-existing Django signatures.
func TestMatchSignature_PytestConftestImportFailure_DoesNotShadowDjangoSignatures(t *testing.T) {
	stderr := "usage: manage.py test [-h] [--verbosity ...]\nmanage.py: error: unrecognized arguments"
	if got := MatchSignature([]byte(stderr)); got != "manage.py usage error" {
		t.Fatalf("MatchSignature(%q) = %q, want %q", stderr, got, "manage.py usage error")
	}
}
