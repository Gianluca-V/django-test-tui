package pyshim

import "testing"

// TestFallbackReason_String triangulates every reason value against its
// human-readable label -- used by the UI's fallback confirmation prompt to
// explain WHY the degraded path was offered (see design: "Fallback
// triggers", three explicitly enumerated cases).
func TestFallbackReason_String(t *testing.T) {
	tests := []struct {
		name   string
		reason FallbackReason
		want   string
	}{
		{name: "none (zero value)", reason: FallbackReasonNone, want: "none"},
		{name: "zero events (trigger a)", reason: FallbackReasonZeroEvents, want: "process exited with no parseable events"},
		{name: "startup timeout (trigger b)", reason: FallbackReasonStartupTimeout, want: "no run_start received within the startup timeout"},
		{name: "malformed threshold (trigger c)", reason: FallbackReasonMalformedThreshold, want: "the event stream crossed the malformed-line threshold"},
		{name: "unknown value", reason: FallbackReason(99), want: "unknown"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.reason.String(); got != tt.want {
				t.Fatalf("String() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestFallbackSignal_ZeroValue proves the zero-value FallbackSignal carries
// FallbackReasonNone (the zero value of FallbackReason) and an empty
// signature -- callers can rely on the zero value never being mistaken for a
// real trigger.
func TestFallbackSignal_ZeroValue(t *testing.T) {
	var sig FallbackSignal
	if sig.Reason != FallbackReasonNone {
		t.Fatalf("zero-value FallbackSignal.Reason = %v, want FallbackReasonNone", sig.Reason)
	}
	if sig.Signature != "" {
		t.Fatalf("zero-value FallbackSignal.Signature = %q, want empty", sig.Signature)
	}
}
