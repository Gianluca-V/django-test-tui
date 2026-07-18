// Package textparse implements the degraded-mode fallback parser: a
// post-hoc, whole-run regex parse of Django's DEFAULT text test output (the
// standard library unittest.TextTestRunner format), used only after one of
// the three fallback triggers has fired and the user has confirmed a
// fallback re-run (see design: "Shim injection mechanics" -> "Fallback
// triggers").
//
// This is explicitly NOT a replacement for the NDJSON protocol: it produces
// a whole-run summary (counts + best-effort failure/traceback text) only
// once the process completes -- there is no live per-test progress. That
// tradeoff is the entire reason this path is called "degraded" rather than
// simply "an alternate runner".
package textparse

import (
	"bufio"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"
)

// ErrSummaryNotFound is returned when the input never contained a "Ran N
// tests" summary line -- e.g. the process crashed before Django's
// TextTestRunner ever produced a report (import failure, syntax error).
// Callers must not treat this as "ran with zero tests"; it means no report
// was produced at all.
var ErrSummaryNotFound = errors.New("textparse: no \"Ran N tests\" summary line found in output")

// FailureDetail is one FAIL/ERROR block extracted from the text report:
// the dotted test id/class Django prints (e.g. "test_foo (app.tests.Foo)"),
// which of the two block kinds it was, and the traceback text captured
// between the block's header separator and the next block or the final
// summary separator.
type FailureDetail struct {
	ID        string
	Kind      string // "FAIL" or "ERROR"
	Traceback string
}

// Summary is the degraded run's post-hoc report: aggregate counts (mirroring
// the NDJSON run_end counters as closely as the text format allows) plus
// best-effort failure/traceback detail. Passed is derived (Total minus every
// other counted category), since the text summary line never reports a
// passed count directly.
type Summary struct {
	Total               int
	Passed              int
	Failed              int
	Errored             int
	Skipped             int
	ExpectedFailures    int
	UnexpectedSuccesses int

	// OK mirrors unittest.TestResult.wasSuccessful(): true unless there was
	// at least one failure, error, or unexpected success (expected failures
	// alone do NOT make a run unsuccessful).
	OK bool

	Failures []FailureDetail
}

var (
	ranLineRe     = regexp.MustCompile(`^Ran (\d+) tests? in`)
	summaryLineRe = regexp.MustCompile(`^(OK|FAILED)\b\s*(\((.*)\))?\s*$`)
	kvRe          = regexp.MustCompile(`([a-zA-Z ]+?)=(\d+)`)
	failHeaderRe  = regexp.MustCompile(`^(FAIL|ERROR): (.+) \((.+)\)\s*$`)
	separatorRe   = regexp.MustCompile(`^={5,}\s*$`)
	dashRe        = regexp.MustCompile(`^-{5,}\s*$`)
)

// Parse reads Django's default text test-report format from r and produces
// a Summary. It is best-effort: unrecognized lines outside a FAIL/ERROR
// block or the final summary are silently ignored (mirroring the NDJSON
// decoder's own "skip and keep going" posture for a stream that can no
// longer be trusted as strictly structured).
func Parse(r io.Reader) (Summary, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 1<<20)

	var lines []string
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	if err := scanner.Err(); err != nil {
		return Summary{}, err
	}

	ranIdx, total, found := findRanLine(lines)
	if !found {
		return Summary{}, ErrSummaryNotFound
	}

	summary := Summary{Total: total, OK: true}
	summarizeResultLine(lines, ranIdx, &summary)
	summary.Passed = derivePassed(summary)
	summary.Failures = extractFailures(lines, ranIdx)

	return summary, nil
}

func findRanLine(lines []string) (idx, total int, found bool) {
	for i, line := range lines {
		if m := ranLineRe.FindStringSubmatch(line); m != nil {
			n, err := strconv.Atoi(m[1])
			if err != nil {
				continue
			}
			return i, n, true
		}
	}
	return 0, 0, false
}

// summarizeResultLine scans forward from the "Ran N tests" line for the
// terminal OK/FAILED line and folds its parenthesized key=value pairs into
// summary.
func summarizeResultLine(lines []string, from int, summary *Summary) {
	for i := from + 1; i < len(lines); i++ {
		m := summaryLineRe.FindStringSubmatch(lines[i])
		if m == nil {
			if strings.TrimSpace(lines[i]) == "" {
				continue
			}
			continue
		}
		status, kv := m[1], m[3]
		summary.OK = status == "OK"
		for _, pair := range kvRe.FindAllStringSubmatch(kv, -1) {
			key := strings.TrimSpace(pair[1])
			n, err := strconv.Atoi(pair[2])
			if err != nil {
				continue
			}
			switch key {
			case "failures":
				summary.Failed = n
			case "errors":
				summary.Errored = n
			case "skipped":
				summary.Skipped = n
			case "expected failures":
				summary.ExpectedFailures = n
			case "unexpected successes":
				summary.UnexpectedSuccesses = n
			}
		}
		return
	}
}

// derivePassed computes Passed as Total minus every other counted category,
// clamped at zero -- the text summary line never reports a passed count
// directly, only the failing/skipping categories.
func derivePassed(s Summary) int {
	p := s.Total - s.Failed - s.Errored - s.Skipped - s.ExpectedFailures - s.UnexpectedSuccesses
	if p < 0 {
		return 0
	}
	return p
}

// extractFailures scans lines[:upTo] for FAIL:/ERROR: blocks: a "====..."
// separator, a header line ("FAIL: test_x (pkg.Class)" or "ERROR: ..."), a
// "----..." separator, then traceback text until the next separator.
func extractFailures(lines []string, upTo int) []FailureDetail {
	var out []FailureDetail
	i := 0
	for i < upTo {
		if !separatorRe.MatchString(lines[i]) {
			i++
			continue
		}
		if i+1 >= upTo {
			break
		}
		header := failHeaderRe.FindStringSubmatch(lines[i+1])
		if header == nil {
			i++
			continue
		}
		// Expect the "----" separator right after the header line.
		bodyStart := i + 2
		if bodyStart < upTo && dashRe.MatchString(lines[bodyStart]) {
			bodyStart++
		}
		bodyEnd := bodyStart
		for bodyEnd < upTo && !separatorRe.MatchString(lines[bodyEnd]) && !dashRe.MatchString(lines[bodyEnd]) {
			bodyEnd++
		}
		traceback := strings.TrimRight(strings.Join(lines[bodyStart:bodyEnd], "\n"), "\n")
		out = append(out, FailureDetail{
			ID:        header[2] + " (" + header[3] + ")",
			Kind:      header[1],
			Traceback: traceback,
		})
		i = bodyEnd
	}
	return out
}
