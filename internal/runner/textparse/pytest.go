package textparse

import (
	"bufio"
	"io"
	"regexp"
	"strings"
)

// pytestSectionHeaderRe matches pytest's "short test summary info" banner,
// e.g. "=========================== short test summary info
// ===========================" -- confirmed against real pytest 9.1.1's
// "-rA --tb=short" output.
var pytestSectionHeaderRe = regexp.MustCompile(`^=+\s*short test summary info\s*=+$`)

// pytestBannerRe matches any "===...=== text ===...===" style banner line,
// used to detect where the short-summary section ends (the final stats
// line, e.g. "1 failed, 1 passed in 0.06s", is itself wrapped in the same
// "=" style and closes the section).
var pytestBannerRe = regexp.MustCompile(`^=+.+=+$`)

// pytestSummaryLineRe matches one per-test line inside the short-summary
// section: "<TAG> <rest>", where TAG is one of pytest's six "-rA" report
// characters spelled out (PASSED/FAILED/ERROR/SKIPPED/XFAIL/XPASS).
var pytestSummaryLineRe = regexp.MustCompile(`^(PASSED|FAILED|ERROR|SKIPPED|XFAIL|XPASS)\s+(.*)$`)

// pytestNoTestsRanRe matches pytest's final banner when zero tests were
// collected at all, e.g. "no tests ran in 0.00s" -- the short-summary
// section never appears in that case even with "-rA", since there is
// nothing to report on.
var pytestNoTestsRanRe = regexp.MustCompile(`no tests ran in [\d.]+s`)

// ParsePytest reads pytest's `-rA --tb=short` text output (see
// engine.PytestInvocation.FallbackArgs) and produces a Summary/FailureDetail
// pair shaped identically to Parse's Django output, so the fallback UI
// (internal/ui/fallback) consumes either engine's degraded re-run
// unchanged (see spec: "Capability: pytest-textparse").
//
// Unlike Django's TextTestRunner report (one terminal line with
// parenthesized, pluralization-sensitive counts), pytest's own "-rA" flag
// reports exactly one line PER TEST in the "short test summary info"
// section -- ParsePytest counts occurrences of each of the 6 tags there
// directly, rather than parsing pytest's own final stats line (e.g.
// "1 failed, 2 passed in 0.01s"), which this function uses only to detect
// the zero-tests-collected case.
func ParsePytest(r io.Reader) (Summary, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 1<<20)

	var lines []string
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	if err := scanner.Err(); err != nil {
		return Summary{}, err
	}

	headerIdx := findPytestSectionHeader(lines)
	if headerIdx == -1 {
		for _, line := range lines {
			if pytestNoTestsRanRe.MatchString(line) {
				return Summary{OK: true}, nil
			}
		}
		return Summary{}, ErrSummaryNotFound
	}

	return summarizePytestSection(lines, headerIdx), nil
}

func findPytestSectionHeader(lines []string) int {
	for i, line := range lines {
		if pytestSectionHeaderRe.MatchString(strings.TrimSpace(line)) {
			return i
		}
	}
	return -1
}

func summarizePytestSection(lines []string, headerIdx int) Summary {
	summary := Summary{OK: true}
	for i := headerIdx + 1; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" {
			continue
		}
		if pytestBannerRe.MatchString(trimmed) {
			break // the final stats line closes the section
		}
		tag, rest, ok := parsePytestSummaryLine(trimmed)
		if !ok {
			continue
		}
		applyPytestSummaryTag(&summary, tag, rest)
	}
	summary.Total = summary.Passed + summary.Failed + summary.Errored + summary.Skipped + summary.ExpectedFailures + summary.UnexpectedSuccesses
	return summary
}

func applyPytestSummaryTag(summary *Summary, tag, rest string) {
	id, reason := splitPytestIDReason(rest)
	switch tag {
	case "PASSED":
		summary.Passed++
	case "FAILED":
		summary.Failed++
		summary.OK = false
		summary.Failures = append(summary.Failures, FailureDetail{ID: id, Kind: "FAIL", Traceback: reason})
	case "ERROR":
		summary.Errored++
		summary.OK = false
		summary.Failures = append(summary.Failures, FailureDetail{ID: id, Kind: "ERROR", Traceback: reason})
	case "SKIPPED":
		summary.Skipped++
	case "XFAIL":
		summary.ExpectedFailures++
	case "XPASS":
		// Non-strict xpass is reported as "XPASS" by pytest's own short
		// summary; a strict xpass instead shows up tagged "FAILED" (pytest
		// itself forces the outcome to failed for xfail_strict=true), so
		// no separate strict-disambiguation is needed or possible from
		// this degraded text alone -- see design's "Outcome mapping":
		// this fallback path does not need the live plugin's private-state
		// disambiguation.
		summary.UnexpectedSuccesses++
		summary.OK = false
	}
}

func parsePytestSummaryLine(line string) (tag, rest string, ok bool) {
	m := pytestSummaryLineRe.FindStringSubmatch(line)
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}

// splitPytestIDReason splits a short-summary line's remainder into the
// nodeid and an optional " - reason" suffix. Not every tag uses the
// dash-separated form (SKIPPED lines read "[1] file.py:10: reason" with no
// " - " at all) -- when no separator is found, the whole remainder is
// treated as the id and the reason is left empty.
func splitPytestIDReason(rest string) (id, reason string) {
	if idx := strings.Index(rest, " - "); idx != -1 {
		return rest[:idx], rest[idx+len(" - "):]
	}
	return rest, ""
}
