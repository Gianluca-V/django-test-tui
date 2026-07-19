package runner

import "regexp"

// signaturePatterns are the known failure-signature regexes matched against
// a run's raw-stderr snapshot (see design: "Signature-heuristic data
// source"). Order matters: the first matching pattern wins. This is used
// ONLY to label the fallback confirmation prompt (e.g. distinguishing "shim
// failed to import" from "a legitimately-failing run") -- never as a
// trigger condition by itself.
var signaturePatterns = []struct {
	label string
	re    *regexp.Regexp
}{
	{label: "shim import failure", re: regexp.MustCompile(`ModuleNotFoundError.*runnershim`)},
	{label: "manage.py usage error", re: regexp.MustCompile(`usage: manage\.py`)},
}

// MatchSignature matches stderr (a bounded raw-stderr snapshot, see
// Run.StderrSnapshot) against the known failure signatures -- Django's
// (signaturePatterns) and pytest's (pytestSignaturePatterns, see
// pytest_signature.go) -- and returns the first matching label, or "" if
// none match. Both engines' patterns are checked unconditionally (Run has
// no engine context of its own -- see design's engine seam), which is safe
// since the two pattern sets match structurally distinct text. An empty
// result is NOT an error -- the caller must still route to the fallback
// confirmation prompt (catch-all); a non-matching signature is never
// silently treated as a real result.
func MatchSignature(stderr []byte) string {
	for _, p := range signaturePatterns {
		if p.re.Match(stderr) {
			return p.label
		}
	}
	for _, p := range pytestSignaturePatterns {
		if p.re.Match(stderr) {
			return p.label
		}
	}
	return ""
}
