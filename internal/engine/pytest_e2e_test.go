package engine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/gianluca-v/django-test-tui/internal/discovery"
	"github.com/gianluca-v/django-test-tui/internal/pyshim"
	"github.com/gianluca-v/django-test-tui/internal/runner"
)

// TestPytestE2E_RealShimAgainstRealPytest is the PRIMARY correctness
// verification for the pytest engine (see Judgment Day verdict on
// sdd/pytest-engine's design: "the real-pytest e2e is the PRIMARY
// correctness mechanism -- assert against a REAL installed pytest, do not
// hand-wave"): it builds one scratch venv (outside the repo, via
// t.TempDir()), pip-installs real pytest + pytest-subtests + pytest-xdist,
// and spawns REAL `pytest -p <pkg>.plugin ...` runs through
// engine.PytestInvocation + runner.Spawn -- the exact same seam
// cmd/runner's composition root uses -- asserting genuine NDJSON events
// arrive over the real OS pipe and decode into the correct outcomes.
//
// Mirrors internal/runner/django_e2e_test.go's shape (scratch venv, fixture
// project, real subprocess through Spawn); lives in package engine rather
// than package pyshim (the tasks artifact's literal suggested path) because
// engine.PytestInvocation is required to build a correct argv/env (the
// "-o addopts=" reset, PYTEST_ADDOPTS blanking, "-p <pkg>.plugin" wiring)
// and internal/pyshim cannot import internal/engine without an import
// cycle (engine already imports pyshim) -- engine is the natural
// composition point that already imports both pyshim and runner cleanly.
func TestPytestE2E_RealShimAgainstRealPytest(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real pytest end-to-end smoke test in -short mode")
	}

	pythonExe := findPytestE2EPython(t)
	venvDir := t.TempDir()
	venvPython := createVenvWithPytest(t, pythonExe, venvDir)

	t.Run("MixedOutcomesSubtestsAndParametrize", func(t *testing.T) {
		testMixedOutcomesSubtestsAndParametrize(t, venvPython)
	})
	t.Run("AddoptsNAutoInIniStillProducesValidStream", func(t *testing.T) {
		testAddoptsNAutoInIniStillProducesValidStream(t, venvPython)
	})
	t.Run("PytestAddoptsEnvNAutoStillProducesValidStream", func(t *testing.T) {
		testPytestAddoptsEnvNAutoStillProducesValidStream(t, venvPython)
	})
	t.Run("CaptureFixtures_DegradedCapfdDocumented_CaplogUnaffected", func(t *testing.T) {
		testCaptureFixturesDegradedCapfdDocumentedCaplogUnaffected(t, venvPython)
	})
	t.Run("BrokenTestModule_SynthesizesErrorNode", func(t *testing.T) {
		testBrokenTestModuleSynthesizesErrorNode(t, venvPython)
	})
	t.Run("BrokenConftestPy_DegradesGracefullyViaGoSideFallback", func(t *testing.T) {
		testBrokenConftestPyDegradesGracefullyViaGoSideFallback(t, venvPython)
	})
	t.Run("NodeIDReconciliation_CollectOnlyMatchesRunPass", func(t *testing.T) {
		testNodeIDReconciliationCollectOnlyMatchesRunPass(t, venvPython)
	})
	t.Run("AutoDetectDiscoverRunFullPipeline", func(t *testing.T) {
		testAutoDetectDiscoverRunFullPipeline(t, venvPython)
	})
}

// --- Scenario: PR4's own full-pipeline proof (task 4.5) ---
//
// Unlike every other subtest above (which constructs Pytest{} directly,
// the PR3 scope boundary), this one starts from Detect(dir) itself -- the
// SAME entry point cmd/runner's composition root uses via
// resolveEngineSelection -- proving the whole chain end-to-end against a
// REAL pytest project with no manage.py: auto-detect selects the pytest
// engine with no coexistence, FindRoot/Discover produce a real structured
// tree via a real `--collect-only` subprocess, and a real run pass through
// Invocation()+runner.Spawn produces live pass/fail/skip results -- not a
// single step hand-waved or faked.

const fixtureFullPipelinePy = `import pytest


def test_bare_pass():
    assert True


def test_bare_fail():
    assert False


class TestGroup:
    def test_method_skip(self):
        pytest.skip("not today")
`

func testAutoDetectDiscoverRunFullPipeline(t *testing.T, venvPython string) {
	projectDir := t.TempDir()
	// pytest.ini is itself the real pytest config signal (see
	// HasRealPytestSignal) -- deliberately no manage.py in this dir, so
	// Detect must auto-select pytest with zero coexistence/ambiguity.
	writeFile(t, projectDir, "pytest.ini", "[pytest]\n")
	writeFile(t, projectDir, "test_pipeline.py", fixtureFullPipelinePy)

	result, err := Detect(projectDir, "")
	if err != nil {
		t.Fatalf("Detect() error = %v, want nil for a real pytest-only project", err)
	}
	if result.Coexistence {
		t.Fatal("Detect().Coexistence = true, want false -- no manage.py in this project")
	}
	if result.Engine == nil || result.Engine.Name() != "pytest" {
		t.Fatalf("Detect().Engine = %+v, want the pytest engine", result.Engine)
	}
	eng := result.Engine

	root, err := eng.FindRoot(projectDir)
	if err != nil {
		t.Fatalf("eng.FindRoot() error = %v", err)
	}

	tree, err := eng.Discover(discovery.Interpreter{Path: venvPython}, root)
	if err != nil {
		t.Fatalf("eng.Discover() error = %v", err)
	}
	wantStatic := []string{
		"test_pipeline.py::test_bare_pass",
		"test_pipeline.py::test_bare_fail",
		"test_pipeline.py::TestGroup::test_method_skip",
	}
	staticIDs := tree.NodeIDSet()
	for _, id := range wantStatic {
		if _, ok := staticIDs[id]; !ok {
			t.Errorf("Discover() tree missing leaf id %q; full set=%v", id, staticIDs)
		}
	}

	events := runPytestE2E(t, venvPython, root, eng.Invocation().(PytestInvocation))
	if len(events.testEnds) != 3 {
		t.Fatalf("run pass produced %d test_end events, want 3; events=%+v", len(events.testEnds), events.testEnds)
	}

	outcomes := map[string]pyshim.Outcome{}
	for _, ev := range events.testEnds {
		outcomes[lastSegment(ev.ID)] = ev.Outcome
	}
	if outcomes["test_bare_pass"] != pyshim.OutcomePass {
		t.Errorf("test_bare_pass outcome = %v, want pass", outcomes["test_bare_pass"])
	}
	if outcomes["test_bare_fail"] != pyshim.OutcomeFail {
		t.Errorf("test_bare_fail outcome = %v, want fail", outcomes["test_bare_fail"])
	}
	if outcomes["test_method_skip"] != pyshim.OutcomeSkip {
		t.Errorf("test_method_skip outcome = %v, want skip", outcomes["test_method_skip"])
	}
	if len(events.runEnds) != 1 {
		t.Fatalf("run_end count = %d, want 1", len(events.runEnds))
	}
}

// --- Scenario: node-id reconciliation invariant (task 3.6) ---
//
// A collect-only Discover() pass and a normal run pass are both invoked
// against the SAME projectDir (pinned cwd/rootdir by construction -- see
// engine.Pytest.Discover's doc comment), so their node ids must already
// coincide by construction for this fixture; ReconcileRuntimeIDs is still
// exercised explicitly (idempotent on a fully-reconciled set) to prove it
// never drops a legitimately-known id even when there is no gap to fill.

const fixtureReconciliationPy = `import pytest


def test_bare():
    assert True


class TestGroup:
    def test_method_a(self):
        assert True

    def test_method_b(self):
        assert True


@pytest.mark.parametrize("value", [1, 2])
def test_parametrized(value):
    assert value > 0
`

func testNodeIDReconciliationCollectOnlyMatchesRunPass(t *testing.T, venvPython string) {
	projectDir := t.TempDir()
	writeFile(t, projectDir, "test_reconcile.py", fixtureReconciliationPy)

	tree, err := (Pytest{}).Discover(discovery.Interpreter{Path: venvPython}, projectDir)
	if err != nil {
		t.Fatalf("Pytest{}.Discover() error = %v", err)
	}
	if len(tree.Errors) != 0 {
		t.Fatalf("Discover() Errors = %+v, want none for a well-formed fixture", tree.Errors)
	}

	staticIDs := tree.NodeIDSet()
	wantStaticLeaves := []string{
		"test_reconcile.py::test_bare",
		"test_reconcile.py::TestGroup::test_method_a",
		"test_reconcile.py::TestGroup::test_method_b",
		"test_reconcile.py::test_parametrized[1]",
		"test_reconcile.py::test_parametrized[2]",
	}
	for _, id := range wantStaticLeaves {
		if _, ok := staticIDs[id]; !ok {
			t.Errorf("collect-only Discover() tree missing leaf id %q; full set=%v", id, staticIDs)
		}
	}

	events := runPytestE2E(t, venvPython, projectDir, PytestInvocation{})
	var runtimeIDs []string
	for _, ev := range events.testEnds {
		runtimeIDs = append(runtimeIDs, ev.ID)
	}
	if len(runtimeIDs) != len(wantStaticLeaves) {
		t.Fatalf("run pass produced %d test_end ids, want %d; ids=%v", len(runtimeIDs), len(wantStaticLeaves), runtimeIDs)
	}

	// Both passes were invoked against the identical projectDir (same
	// cwd/rootdir resolution) -- the collect-only tree must already
	// contain every runtime id with NO reconciliation gap.
	for _, id := range runtimeIDs {
		if _, ok := staticIDs[id]; !ok {
			t.Errorf("runtime id %q from the run pass was never seen by the collect-only pass (reconciliation gap); static set=%v", id, staticIDs)
		}
	}

	// ReconcileRuntimeIDs must still be safe to call unconditionally (the
	// production caller doesn't know in advance whether a gap exists) --
	// on a fully-reconciled set it must be a no-op that drops nothing.
	reconciled := tree.ReconcileRuntimeIDs(runtimeIDs)
	reconciledIDs := reconciled.NodeIDSet()
	if len(reconciledIDs) != len(staticIDs) {
		t.Fatalf("ReconcileRuntimeIDs() on an already-complete tree changed the node count: before=%d after=%d", len(staticIDs), len(reconciledIDs))
	}
	for id := range staticIDs {
		if _, ok := reconciledIDs[id]; !ok {
			t.Errorf("ReconcileRuntimeIDs() dropped pre-existing id %q", id)
		}
	}
}

// --- Scenario: mixed outcomes + subtests + parametrize [JD1] ---

const fixtureMixedOutcomesPy = `import pytest


def test_pass():
    assert True


def test_fail():
    assert 1 == 2


def test_error(missing_fixture):
    assert True


def test_skip():
    pytest.skip("nope")


@pytest.mark.xfail(reason="known bug")
def test_xfail():
    assert False


@pytest.mark.xfail(reason="unexpectedly ok")
def test_xpass():
    assert True


@pytest.mark.parametrize("value", [1, 2, 3])
def test_parametrized(value):
    assert value > 0


def test_with_subtests(subtests):
    for value in (1, 2, 3):
        with subtests.test(value=value):
            assert value != 2
`

func testMixedOutcomesSubtestsAndParametrize(t *testing.T, venvPython string) {
	projectDir := t.TempDir()
	writeFile(t, projectDir, "test_mixed.py", fixtureMixedOutcomesPy)

	events := runPytestE2E(t, venvPython, projectDir, PytestInvocation{})

	outcomeBySuffix := map[string]pyshim.Outcome{}
	for _, ev := range events.testEnds {
		outcomeBySuffix[lastSegment(ev.ID)] = ev.Outcome
	}

	want := map[string]pyshim.Outcome{
		"test_pass":            pyshim.OutcomePass,
		"test_fail":            pyshim.OutcomeFail,
		"test_error":           pyshim.OutcomeError,
		"test_skip":            pyshim.OutcomeSkip,
		"test_xfail":           pyshim.OutcomeExpectedFailure,
		"test_xpass":           pyshim.OutcomeUnexpectedSuccess,
		"test_parametrized[1]": pyshim.OutcomePass,
		"test_parametrized[2]": pyshim.OutcomePass,
		"test_parametrized[3]": pyshim.OutcomePass,
		"test_with_subtests":   pyshim.OutcomeFail, // value=2 subtest fails; fail outranks pass
	}
	for suffix, wantOutcome := range want {
		got, ok := outcomeBySuffix[suffix]
		if !ok {
			t.Errorf("no test_end observed ending in %q; all test_ends: %+v", suffix, events.testEnds)
			continue
		}
		if got != wantOutcome {
			t.Errorf("outcome for %q = %q, want %q", suffix, got, wantOutcome)
		}
	}

	if len(events.subtestEnds) != 3 {
		t.Fatalf("subtest_end count = %d, want 3", len(events.subtestEnds))
	}
	subtestPass, subtestFail := 0, 0
	for _, s := range events.subtestEnds {
		switch s.Outcome {
		case pyshim.OutcomePass:
			subtestPass++
		case pyshim.OutcomeFail:
			subtestFail++
		}
	}
	if subtestPass != 2 || subtestFail != 1 {
		t.Errorf("subtest outcomes = pass:%d fail:%d, want pass:2 fail:1", subtestPass, subtestFail)
	}

	if len(events.runEnds) != 1 {
		t.Fatalf("run_end count = %d, want exactly 1", len(events.runEnds))
	}
	re := events.runEnds[0]
	// passed: test_pass + 3 parametrized = 4; failed: test_fail + test_with_subtests = 2.
	assertCount(t, "passed", re.Passed, 4)
	assertCount(t, "failed", re.Failed, 2)
	assertCount(t, "errored", re.Errored, 1)
	assertCount(t, "skipped", re.Skipped, 1)
	assertCount(t, "expected_failures", re.ExpectedFailures, 1)
	assertCount(t, "unexpected_successes", re.UnexpectedSuccesses, 1)
	total := re.Passed + re.Failed + re.Errored + re.Skipped + re.ExpectedFailures + re.UnexpectedSuccesses
	if total != 10 {
		t.Errorf("run_end total (summed) = %d, want 10 (10 collected test items)", total)
	}
}

// --- Scenario: addopts = -n auto (ini) must not crash the invocation ---

const fixtureAddoptsNAutoIni = `[pytest]
addopts = -n auto
`

const fixtureOnePassingTestPy = `def test_it():
    assert True
`

func testAddoptsNAutoInIniStillProducesValidStream(t *testing.T, venvPython string) {
	projectDir := t.TempDir()
	writeFile(t, projectDir, "pytest.ini", fixtureAddoptsNAutoIni)
	writeFile(t, projectDir, "test_it.py", fixtureOnePassingTestPy)

	events := runPytestE2E(t, venvPython, projectDir, PytestInvocation{})

	if len(events.runEnds) != 1 {
		t.Fatalf("run_end count = %d, want 1 (addopts=-n auto must be neutralized by \"-o addopts=\", not crash the invocation)", len(events.runEnds))
	}
	if events.runEnds[0].Passed != 1 {
		t.Errorf("run_end.passed = %d, want 1", events.runEnds[0].Passed)
	}
}

// --- Scenario: PYTEST_ADDOPTS=-n auto (env) must not crash the invocation ---

func testPytestAddoptsEnvNAutoStillProducesValidStream(t *testing.T, venvPython string) {
	projectDir := t.TempDir()
	writeFile(t, projectDir, "test_it.py", fixtureOnePassingTestPy)

	extracted, err := pyshim.ExtractPytest()
	if err != nil {
		t.Fatalf("pyshim.ExtractPytest() error = %v", err)
	}
	defer extracted.Cleanup()

	baseEnv := append(append([]string{}, os.Environ()...), "PYTEST_ADDOPTS=-n auto")
	cfg := runner.Config{Extracted: extracted, BaseEnv: baseEnv, Invocation: PytestInvocation{}}

	r, err := runner.Spawn(context.Background(), venvPython, projectDir, cfg)
	if err != nil {
		t.Fatalf("Spawn() error = %v", err)
	}
	events := drainPytestEvents(t, r, "PYTEST_ADDOPTS=-n auto regression")

	if len(events.runEnds) != 1 {
		t.Fatalf("run_end count = %d, want 1 (env PYTEST_ADDOPTS=-n auto must be blanked by Env(), not crash the invocation)", len(events.runEnds))
	}
	if events.runEnds[0].Passed != 1 {
		t.Errorf("run_end.passed = %d, want 1", events.runEnds[0].Passed)
	}
}

// --- Scenario: capsys/capfd degraded-capture is documented+accepted; caplog unaffected ---

const fixtureCaptureFixturesPy = `import logging
import os


def test_capfd_degraded(capfd):
    # capfd performs its own dup2 on fd 1, racing --capture=no's own
    # fd-level redirect -- this is a documented, accepted degraded-capture
    # boundary (see design: "Known degraded-capture boundary"), not
    # asserted precisely here; the test only needs to complete and report
    # pass, proving the shim's own NDJSON stream survives the fd race
    # rather than corrupting or hanging.
    os.write(1, b"raw-fd-write\n")
    capfd.readouterr()
    assert True


def test_caplog_unaffected(caplog):
    with caplog.at_level(logging.INFO):
        logging.getLogger(__name__).info("hello-from-caplog")
    assert "hello-from-caplog" in caplog.text


def test_after_capture_fixtures_still_reports_normally():
    assert True
`

func testCaptureFixturesDegradedCapfdDocumentedCaplogUnaffected(t *testing.T, venvPython string) {
	projectDir := t.TempDir()
	writeFile(t, projectDir, "test_capture.py", fixtureCaptureFixturesPy)

	events := runPytestE2E(t, venvPython, projectDir, PytestInvocation{})

	if len(events.runEnds) != 1 {
		t.Fatalf("run_end count = %d, want 1", len(events.runEnds))
	}
	re := events.runEnds[0]
	if re.Passed != 3 {
		t.Errorf("run_end.passed = %d, want 3 (all three tests pass regardless of the documented capfd fd race)", re.Passed)
	}
	if re.Failed != 0 || re.Errored != 0 {
		t.Errorf("run_end = %+v, want no failures/errors -- the fd race must degrade capture, not test outcomes", re)
	}

	outcomeBySuffix := map[string]pyshim.Outcome{}
	for _, ev := range events.testEnds {
		outcomeBySuffix[lastSegment(ev.ID)] = ev.Outcome
	}
	for _, name := range []string{"test_capfd_degraded", "test_caplog_unaffected", "test_after_capture_fixtures_still_reports_normally"} {
		if outcomeBySuffix[name] != pyshim.OutcomePass {
			t.Errorf("outcome for %q = %q, want pass", name, outcomeBySuffix[name])
		}
	}
}

// --- Scenario: a broken (non-conftest) test module synthesizes an error node [JD2] ---

const fixtureBrokenModulePy = `import nonexistent_module_pytest_e2e_pr2b

def test_never_collected():
    assert True
`

func testBrokenTestModuleSynthesizesErrorNode(t *testing.T, venvPython string) {
	projectDir := t.TempDir()
	writeFile(t, projectDir, "test_broken.py", fixtureBrokenModulePy)
	writeFile(t, projectDir, "test_good.py", fixtureOnePassingTestPy)

	events := runPytestE2E(t, venvPython, projectDir, PytestInvocation{})

	var errorEnd *pyshim.Event
	for i, ev := range events.testEnds {
		if ev.Outcome == pyshim.OutcomeError {
			errorEnd = &events.testEnds[i]
		}
	}
	if errorEnd == nil {
		t.Fatalf("no error test_end observed for the broken module; test_ends: %+v", events.testEnds)
	}
	if lastSegment(errorEnd.ID) != "test_broken.py" {
		t.Errorf("error test_end id = %q, want it to end in test_broken.py", errorEnd.ID)
	}
	if errorEnd.Traceback == "" {
		t.Errorf("error test_end for the broken module has no traceback, want the collection traceback")
	}

	if len(events.runEnds) != 1 {
		t.Fatalf("run_end count = %d, want 1 (the good sibling module must still run despite the broken one)", len(events.runEnds))
	}
	re := events.runEnds[0]
	if re.Passed != 1 {
		t.Errorf("run_end.passed = %d, want 1 (test_good.py must still run)", re.Passed)
	}
	if re.Errored != 1 {
		t.Errorf("run_end.errored = %d, want 1 (the synthesized error node)", re.Errored)
	}
}

// --- Scenario: a broken conftest.py degrades gracefully via the Go-side fallback path ---

const fixtureBrokenConftestPy = `import nonexistent_module_pytest_e2e_pr2b_conftest
`

func testBrokenConftestPyDegradesGracefullyViaGoSideFallback(t *testing.T, venvPython string) {
	projectDir := t.TempDir()
	writeFile(t, projectDir, "conftest.py", fixtureBrokenConftestPy)
	writeFile(t, projectDir, "test_it.py", fixtureOnePassingTestPy)

	extracted, err := pyshim.ExtractPytest()
	if err != nil {
		t.Fatalf("pyshim.ExtractPytest() error = %v", err)
	}
	defer extracted.Cleanup()

	cfg := runner.Config{Extracted: extracted, BaseEnv: os.Environ(), Invocation: PytestInvocation{}}
	r, err := runner.Spawn(context.Background(), venvPython, projectDir, cfg)
	if err != nil {
		t.Fatalf("Spawn() error = %v", err)
	}

	// Drain events (must be empty -- a root conftest.py failure aborts
	// pytest before a single NDJSON event is emitted, see design) while
	// racing for the fallback signal, exactly like a real caller would.
	var sawAnyEvent bool
	deadline := time.After(30 * time.Second)
drain:
	for {
		select {
		case _, ok := <-r.Events():
			if !ok {
				// events channel closed -- fall through to check Fallback/Done below
				break drain
			}
			sawAnyEvent = true
		case sig := <-r.Fallback():
			if sawAnyEvent {
				t.Fatalf("fallback fired (%s) after observing a real event -- a broken conftest.py must never emit any event first", sig.Reason)
			}
			if sig.Reason != pyshim.FallbackReasonZeroEvents {
				t.Errorf("FallbackSignal.Reason = %v, want FallbackReasonZeroEvents", sig.Reason)
			}
			if sig.Signature != "pytest conftest.py import failure" {
				t.Errorf("FallbackSignal.Signature = %q, want %q (stderr = %s)", sig.Signature, "pytest conftest.py import failure", sig.Stderr)
			}
			// Signal observed -- the graceful-degradation path is proven;
			// still wait for Done() below to confirm the process actually
			// terminated (not a hang).
		case <-deadline:
			t.Fatalf("timed out waiting for the broken-conftest.py run to reach a terminal state (no hang expected); stderr=%s", r.StderrSnapshot())
		}
	}
	if sawAnyEvent {
		t.Fatalf("observed a real NDJSON event from a run with a broken root conftest.py -- expected zero events (process aborts before collection)")
	}

	select {
	case <-r.Done():
	case <-time.After(15 * time.Second):
		t.Fatalf("timed out waiting for Done() after a broken-conftest.py run")
	}
}

// --- shared helpers ---

type pytestE2EEvents struct {
	testEnds    []pyshim.Event
	subtestEnds []pyshim.Event
	runEnds     []pyshim.Event
}

// runPytestE2E extracts the pytest shim, spawns a real pytest run against
// projectDir via runner.Spawn (the exact production seam), and drains its
// NDJSON events, failing the test on a fallback trigger (a mixed-outcome
// or addopts-regression scenario must never degrade) or a timeout.
func runPytestE2E(t *testing.T, venvPython, projectDir string, inv PytestInvocation) pytestE2EEvents {
	t.Helper()

	extracted, err := pyshim.ExtractPytest()
	if err != nil {
		t.Fatalf("pyshim.ExtractPytest() error = %v", err)
	}
	defer extracted.Cleanup()

	cfg := runner.Config{Extracted: extracted, BaseEnv: os.Environ(), Invocation: inv}
	r, err := runner.Spawn(context.Background(), venvPython, projectDir, cfg)
	if err != nil {
		t.Fatalf("Spawn() error = %v", err)
	}
	return drainPytestEvents(t, r, "real pytest run")
}

func drainPytestEvents(t *testing.T, r *runner.Run, label string) pytestE2EEvents {
	t.Helper()
	var out pytestE2EEvents
	deadline := time.After(90 * time.Second)
drain:
	for {
		select {
		case ev, ok := <-r.Events():
			if !ok {
				break drain
			}
			switch ev.Event {
			case pyshim.EventTestEnd:
				out.testEnds = append(out.testEnds, ev)
			case pyshim.EventSubtestEnd:
				out.subtestEnds = append(out.subtestEnds, ev)
			case pyshim.EventRunEnd:
				out.runEnds = append(out.runEnds, ev)
			}
		case sig := <-r.Fallback():
			t.Fatalf("%s: unexpected fallback trigger fired (reason=%s signature=%q stderr=%s)", label, sig.Reason, sig.Signature, sig.Stderr)
		case <-deadline:
			t.Fatalf("%s: timed out waiting for NDJSON events; stderr=%s", label, r.StderrSnapshot())
		}
	}

	select {
	case <-r.Done():
	case <-time.After(15 * time.Second):
		t.Fatalf("%s: timed out waiting for Done()", label)
	}
	return out
}

func assertCount(t *testing.T, label string, got, want int) {
	t.Helper()
	if got != want {
		t.Errorf("run_end.%s = %d, want %d", label, got, want)
	}
}

// lastSegment returns the trailing "::"-or-"/"-delimited segment of a
// pytest nodeid's own last path component, e.g. "test_mixed.py::test_pass"
// -> "test_pass", "test_mixed.py::test_parametrized[1]" ->
// "test_parametrized[1]", "test_broken.py" -> "test_broken.py".
func lastSegment(nodeid string) string {
	if idx := lastIndex(nodeid, "::"); idx != -1 {
		return nodeid[idx+2:]
	}
	if idx := lastIndex(nodeid, "/"); idx != -1 {
		return nodeid[idx+1:]
	}
	return nodeid
}

func lastIndex(s, sub string) int {
	last := -1
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			last = i
		}
	}
	return last
}

func writeFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(full), err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
}

// findPytestE2EPython and createVenvWithPytest mirror
// internal/runner/django_e2e_test.go's findSmokeTestPython/
// createVenvWithDjango: a scratch venv outside the repo
// (t.TempDir() resolves under the OS temp root), pip-installing real
// pytest + pytest-subtests + pytest-xdist. Skips (never fails) on a
// missing interpreter or network/pip unavailability -- an environment
// gap, not a code defect.
func findPytestE2EPython(t *testing.T) string {
	t.Helper()
	candidates := []string{"python3", "python"}
	if runtime.GOOS == "windows" {
		candidates = []string{"python", "python3"}
	}
	for _, candidate := range candidates {
		if p, err := exec.LookPath(candidate); err == nil {
			return p
		}
	}
	t.Skip("no python interpreter found on PATH; skipping real pytest end-to-end test")
	return ""
}

func createVenvWithPytest(t *testing.T, pythonExe, venvDir string) string {
	t.Helper()

	if out, err := exec.Command(pythonExe, "-m", "venv", venvDir).CombinedOutput(); err != nil {
		t.Skipf("could not create a scratch venv (%v): %s", err, out)
	}

	venvPython := pytestVenvPythonPath(venvDir)
	installCmd := exec.Command(venvPython, "-m", "pip", "install", "--quiet", "pytest", "pytest-subtests", "pytest-xdist")
	if out, err := installCmd.CombinedOutput(); err != nil {
		t.Skipf("could not pip install pytest/pytest-subtests/pytest-xdist into the scratch venv (network/pip unavailable?): %v: %s", err, out)
	}
	return venvPython
}

func pytestVenvPythonPath(venvDir string) string {
	if runtime.GOOS == "windows" {
		return filepath.Join(venvDir, "Scripts", "python.exe")
	}
	return filepath.Join(venvDir, "bin", "python")
}
