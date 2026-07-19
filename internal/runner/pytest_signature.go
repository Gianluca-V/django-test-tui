package runner

import "regexp"

// pytestSignaturePatterns are pytest-specific failure-signature regexes,
// checked by MatchSignature alongside signaturePatterns -- see design:
// "Broken conftest.py import failure is a separate failure mode, handled
// Go-side, not here" (a root-level conftest.py failure raises
// ConftestImportFailure and pytest exits before the plugin's
// pytest_collectreport hook -- or any hook -- ever runs, so there is no
// NDJSON event for the plugin to synthesize; the runner's existing
// zero-events fallback trigger already routes this to the confirmation
// prompt, this pattern only supplies a distinct label for it instead of an
// empty/unknown one).
//
// The exact stderr text below was confirmed empirically against a real
// installed pytest 9.1.1: both an import error and a syntax error inside
// conftest.py produce the identical "ImportError while loading conftest"
// header (the underlying exception type varies, the header does not), and
// the process exits with code 4 (pytest's EXIT_USAGEERROR) in both cases.
var pytestSignaturePatterns = []struct {
	label string
	re    *regexp.Regexp
}{
	{label: "pytest conftest.py import failure", re: regexp.MustCompile(`ImportError while loading conftest`)},
}
