package textparse

import (
	"errors"
	"strings"
	"testing"
)

// pytestMixedOutput is real pytest 9.1.1's `-rA --tb=short` output for a
// suite with one of each outcome (pass/fail/error/skip/xfail/xpass),
// captured verbatim from a real run against a scratch venv (see task
// 2b.7's real-e2e verification) -- not hand-invented text.
const pytestMixedOutput = `.FEsxX                                                                   [100%]
=================================== ERRORS ====================================
________________________ ERROR at setup of test_error _________________________
file C:\proj\test_mixed.py, line 9
  def test_error(missing_fixture):
E       fixture 'missing_fixture' not found

C:\proj\test_mixed.py:9
================================== FAILURES ===================================
__________________________________ test_fail __________________________________
test_mixed.py:7: in test_fail
    assert 1 == 2
E   assert 1 == 2
=================================== PASSES ====================================
=================================== XPASSES ===================================
=========================== short test summary info ===========================
PASSED test_mixed.py::test_pass
SKIPPED [1] test_mixed.py:13: nope
XFAIL test_mixed.py::test_xfail - known bug
XPASS test_mixed.py::test_xpass - unexpectedly ok
ERROR test_mixed.py::test_error
FAILED test_mixed.py::test_fail - assert 1 == 2
1 failed, 1 passed, 1 skipped, 1 xfailed, 1 xpassed, 1 error in 0.06s
`

func TestParsePytest_MixedOutcomes_CountsAndFailureDetailsMatch(t *testing.T) {
	summary, err := ParsePytest(strings.NewReader(pytestMixedOutput))
	if err != nil {
		t.Fatalf("ParsePytest() error = %v, want nil", err)
	}

	if summary.Total != 6 {
		t.Errorf("Total = %d, want 6", summary.Total)
	}
	if summary.Passed != 1 {
		t.Errorf("Passed = %d, want 1", summary.Passed)
	}
	if summary.Failed != 1 {
		t.Errorf("Failed = %d, want 1", summary.Failed)
	}
	if summary.Errored != 1 {
		t.Errorf("Errored = %d, want 1", summary.Errored)
	}
	if summary.Skipped != 1 {
		t.Errorf("Skipped = %d, want 1", summary.Skipped)
	}
	if summary.ExpectedFailures != 1 {
		t.Errorf("ExpectedFailures = %d, want 1", summary.ExpectedFailures)
	}
	if summary.UnexpectedSuccesses != 1 {
		t.Errorf("UnexpectedSuccesses = %d, want 1", summary.UnexpectedSuccesses)
	}
	if summary.OK {
		t.Errorf("OK = true, want false (a failure, an error, and an xpass are all present)")
	}

	if len(summary.Failures) != 2 {
		t.Fatalf("Failures = %+v, want exactly 2 entries (FAILED + ERROR)", summary.Failures)
	}
	byKind := map[string]FailureDetail{}
	for _, f := range summary.Failures {
		byKind[f.Kind] = f
	}
	fail, ok := byKind["FAIL"]
	if !ok {
		t.Fatalf("Failures missing a FAIL entry: %+v", summary.Failures)
	}
	if fail.ID != "test_mixed.py::test_fail" || fail.Traceback != "assert 1 == 2" {
		t.Errorf("FAIL entry = %+v, want ID=test_mixed.py::test_fail Traceback=%q", fail, "assert 1 == 2")
	}
	errEntry, ok := byKind["ERROR"]
	if !ok {
		t.Fatalf("Failures missing an ERROR entry: %+v", summary.Failures)
	}
	if errEntry.ID != "test_mixed.py::test_error" {
		t.Errorf("ERROR entry ID = %q, want %q", errEntry.ID, "test_mixed.py::test_error")
	}
}

func TestParsePytest_AllPassing_OKTrueNoFailures(t *testing.T) {
	const output = `..                                                                       [100%]
=========================== short test summary info ===========================
PASSED test_mod.py::test_a
PASSED test_mod.py::test_b
2 passed in 0.01s
`
	summary, err := ParsePytest(strings.NewReader(output))
	if err != nil {
		t.Fatalf("ParsePytest() error = %v, want nil", err)
	}
	if !summary.OK {
		t.Errorf("OK = false, want true (both tests passed)")
	}
	if summary.Total != 2 || summary.Passed != 2 {
		t.Errorf("Total/Passed = %d/%d, want 2/2", summary.Total, summary.Passed)
	}
	if len(summary.Failures) != 0 {
		t.Errorf("Failures = %+v, want none", summary.Failures)
	}
}

func TestParsePytest_NoTestsCollected_ReturnsZeroSummaryNotError(t *testing.T) {
	const output = `no tests ran in 0.00s
`
	summary, err := ParsePytest(strings.NewReader(output))
	if err != nil {
		t.Fatalf("ParsePytest() error = %v, want nil", err)
	}
	if !summary.OK || summary.Total != 0 {
		t.Errorf("summary = %+v, want OK=true Total=0", summary)
	}
}

func TestParsePytest_NoRecognizableOutput_SurfacesErrSummaryNotFound(t *testing.T) {
	const output = `ImportError while loading conftest 'C:\proj\conftest.py'.
E   ModuleNotFoundError: No module named 'nonexistent_module'
`
	_, err := ParsePytest(strings.NewReader(output))
	if !errors.Is(err, ErrSummaryNotFound) {
		t.Fatalf("ParsePytest() error = %v, want ErrSummaryNotFound", err)
	}
}
