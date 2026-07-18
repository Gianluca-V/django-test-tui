package pyshim

// FallbackReason identifies which of the three explicitly-enumerated
// fallback triggers fired (see design: "Shim injection mechanics" ->
// "Fallback triggers"):
//
//   - FallbackReasonZeroEvents: (a) immediate / catch-all -- the child
//     process has exited with zero parseable NDJSON events observed, no
//     signature match required. Also catches a non-zero exit with zero
//     events.
//   - FallbackReasonStartupTimeout: (b) the process is still running but no
//     run_start arrived within the startup timeout.
//   - FallbackReasonMalformedThreshold: (c) the malformed-line counter
//     crossed its per-run threshold during an otherwise-live run; any live
//     per-test results already displayed must be discarded on confirmed
//     re-run (a UI-level responsibility, not encoded here).
//
// FallbackReasonNone is the zero value: no trigger has fired.
type FallbackReason int

const (
	FallbackReasonNone FallbackReason = iota
	FallbackReasonZeroEvents
	FallbackReasonStartupTimeout
	FallbackReasonMalformedThreshold
)

// String returns a human-readable label for reason, used verbatim by the
// UI's fallback confirmation prompt to explain why the degraded path is
// being offered.
func (r FallbackReason) String() string {
	switch r {
	case FallbackReasonNone:
		return "none"
	case FallbackReasonZeroEvents:
		return "process exited with no parseable events"
	case FallbackReasonStartupTimeout:
		return "no run_start received within the startup timeout"
	case FallbackReasonMalformedThreshold:
		return "the event stream crossed the malformed-line threshold"
	default:
		return "unknown"
	}
}

// FallbackSignal is delivered once (at most) per run when a fallback
// trigger fires. Signature is the raw-stderr failure-signature heuristic's
// match label (e.g. "shim import failure"), used ONLY to label the
// confirmation prompt -- never as a trigger condition by itself. An empty
// Signature means no known signature matched; the trigger still routes to
// the confirmation prompt regardless (catch-all -- never silently treated
// as a real result). Stderr is a bounded diagnostic snapshot taken at
// trigger time.
type FallbackSignal struct {
	Reason    FallbackReason
	Signature string
	Stderr    []byte
}
