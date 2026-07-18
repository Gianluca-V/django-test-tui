package runner

import "testing"

// TestMatchSignature_KnownFailureSignatures triangulates the raw-stderr
// failure-signature heuristic against every known signature enumerated by
// the design ("ModuleNotFoundError.*runnershim", shim tracebacks,
// "usage: manage.py") -- used ONLY to label the fallback confirmation
// prompt, never as a trigger condition by itself (see design:
// "Signature-heuristic data source").
func TestMatchSignature_KnownFailureSignatures(t *testing.T) {
	tests := []struct {
		name   string
		stderr string
		want   string
	}{
		{
			name:   "shim import failure",
			stderr: "Traceback (most recent call last):\n  File \"manage.py\", line 5\nModuleNotFoundError: No module named 'runnershim_deadbeef'",
			want:   "shim import failure",
		},
		{
			name:   "manage.py usage error",
			stderr: "usage: manage.py test [-h] [--verbosity ...]\nmanage.py: error: unrecognized arguments",
			want:   "manage.py usage error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := MatchSignature([]byte(tt.stderr)); got != tt.want {
				t.Fatalf("MatchSignature(%q) = %q, want %q", tt.stderr, got, tt.want)
			}
		})
	}
}

// TestMatchSignature_NonMatchingStderr_ReturnsEmpty covers the catch-all
// requirement: a stderr snapshot that matches none of the known signatures
// must return an empty label -- callers still route to the confirmation
// prompt (the empty label is not itself an error), never silently treat the
// run as a real result.
func TestMatchSignature_NonMatchingStderr_ReturnsEmpty(t *testing.T) {
	tests := []struct {
		name   string
		stderr string
	}{
		{name: "empty stderr", stderr: ""},
		{name: "unrelated application error", stderr: "django.db.utils.OperationalError: no such table: app_widget"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := MatchSignature([]byte(tt.stderr)); got != "" {
				t.Fatalf("MatchSignature(%q) = %q, want empty (no known signature)", tt.stderr, got)
			}
		})
	}
}
