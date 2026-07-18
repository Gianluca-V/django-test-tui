// Package textparse tests: table-driven golden samples covering the
// degraded-mode parser's behavior against Django's default (unittest)
// TextTestRunner text output -- see design: "invoking
// internal/runner/textparse (regex over default text output; failures-only,
// no per-test capture)".
package textparse

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
)

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatalf("read testdata/%s: %v", name, err)
	}
	return data
}

func TestParse_AllPass(t *testing.T) {
	data := readTestdata(t, "all_pass.txt")

	got, err := Parse(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("Parse() error = %v, want nil", err)
	}

	want := Summary{Total: 3, Passed: 3, OK: true}
	if got.Total != want.Total || got.Passed != want.Passed || !got.OK {
		t.Fatalf("Parse() = %+v, want %+v", got, want)
	}
	if len(got.Failures) != 0 {
		t.Fatalf("Parse() Failures = %+v, want none", got.Failures)
	}
}

// TestParse_MixedOutcomes_ExtractsFailuresWithTracebacks triangulates
// against a real FAIL/ERROR block layout: it must derive Passed from the
// total minus every non-passing category, and capture each failure's id,
// kind, and traceback text -- not just the aggregate counts.
func TestParse_MixedOutcomes_ExtractsFailuresWithTracebacks(t *testing.T) {
	data := readTestdata(t, "mixed_fail_error_skip.txt")

	got, err := Parse(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("Parse() error = %v, want nil", err)
	}

	if got.Total != 5 {
		t.Fatalf("Total = %d, want 5", got.Total)
	}
	if got.Failed != 1 || got.Errored != 1 || got.Skipped != 1 {
		t.Fatalf("Failed/Errored/Skipped = %d/%d/%d, want 1/1/1", got.Failed, got.Errored, got.Skipped)
	}
	if got.Passed != 2 {
		t.Fatalf("Passed = %d, want 2 (5 total - 1 fail - 1 error - 1 skip)", got.Passed)
	}
	if got.OK {
		t.Fatalf("OK = true, want false for a run with failures")
	}

	if len(got.Failures) != 2 {
		t.Fatalf("Failures = %+v, want exactly 2 entries", got.Failures)
	}
	errEntry, failEntry := got.Failures[0], got.Failures[1]
	if errEntry.Kind != "ERROR" || errEntry.ID != "test_error (app.tests.FooTest)" {
		t.Errorf("Failures[0] = %+v, want Kind=ERROR ID=%q", errEntry, "test_error (app.tests.FooTest)")
	}
	if !strings.Contains(errEntry.Traceback, "ValueError: boom") {
		t.Errorf("Failures[0].Traceback = %q, want it to contain %q", errEntry.Traceback, "ValueError: boom")
	}
	if failEntry.Kind != "FAIL" || failEntry.ID != "test_fail (app.tests.FooTest)" {
		t.Errorf("Failures[1] = %+v, want Kind=FAIL ID=%q", failEntry, "test_fail (app.tests.FooTest)")
	}
	if !strings.Contains(failEntry.Traceback, "AssertionError: 1 != 2") {
		t.Errorf("Failures[1].Traceback = %q, want it to contain %q", failEntry.Traceback, "AssertionError: 1 != 2")
	}
}

func TestParse_ExpectedFailure_StillOK(t *testing.T) {
	data := readTestdata(t, "expected_failure.txt")

	got, err := Parse(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("Parse() error = %v, want nil", err)
	}
	if !got.OK {
		t.Fatalf("OK = false, want true (expected failures alone do not fail a unittest run)")
	}
	if got.ExpectedFailures != 1 {
		t.Fatalf("ExpectedFailures = %d, want 1", got.ExpectedFailures)
	}
	if got.Passed != 3 {
		t.Fatalf("Passed = %d, want 3 (4 total - 1 expected failure)", got.Passed)
	}
}

func TestParse_UnexpectedSuccess_IsAFailure(t *testing.T) {
	data := readTestdata(t, "unexpected_success.txt")

	got, err := Parse(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("Parse() error = %v, want nil", err)
	}
	if got.OK {
		t.Fatalf("OK = true, want false (unittest treats unexpected successes as a failure)")
	}
	if got.UnexpectedSuccesses != 1 {
		t.Fatalf("UnexpectedSuccesses = %d, want 1", got.UnexpectedSuccesses)
	}
	if got.Passed != 3 {
		t.Fatalf("Passed = %d, want 3 (4 total - 1 unexpected success)", got.Passed)
	}
}

// TestParse_NoSummaryLine_ReturnsErrSummaryNotFound covers the degraded
// path's own failure mode: input with no "Ran N tests" line at all (e.g.
// the fallback re-run itself failed to even start Django) must not silently
// report a fabricated all-zero Summary -- callers need to distinguish "ran
// with zero tests" from "never produced a report at all".
func TestParse_NoSummaryLine_ReturnsErrSummaryNotFound(t *testing.T) {
	data := readTestdata(t, "no_summary.txt")

	_, err := Parse(bytes.NewReader(data))
	if !errors.Is(err, ErrSummaryNotFound) {
		t.Fatalf("Parse() error = %v, want ErrSummaryNotFound", err)
	}
}
