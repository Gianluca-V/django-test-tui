"""pytester coverage for task 2b.3 [JD2]: pytest_collectreport-driven
collection-error synthesis against a REAL installed pytest -- a broken
(non-conftest) TEST MODULE that fails to import must synthesize a
test_start + test_end{outcome:"error"} pair and fold into run_end's
"errored" counter, exactly like every other error outcome, instead of
being silently absent from the NDJSON stream (see design: "pytest_
collectreport(report)").

Broken conftest.py is a SEPARATE, Go-side-handled failure mode (see
internal/runner/pytest_signature_test.go) and is deliberately NOT covered
here -- a root-level conftest.py failure never reaches pytest_collectreport
at all (ConftestImportFailure aborts before collection), so there is
nothing for this plugin-side hook to synthesize in that case.
"""
from conftest import events, run_shim


def test_broken_test_module_synthesizes_an_error_test_end(pytester):
    pytester.makepyfile(
        test_broken="""
            import nonexistent_module_xyz_pr2b

            def test_never_collected():
                assert True
        """,
        test_good="""
            def test_pass():
                assert True
        """,
    )
    result = run_shim(pytester)
    all_events = events(result)

    test_ends = [e for e in all_events if e["event"] == "test_end"]
    error_ends = [e for e in test_ends if e["outcome"] == "error"]
    assert len(error_ends) == 1, f"expected exactly one synthesized error test_end, got {error_ends}"
    assert error_ends[0]["id"].endswith("test_broken.py")
    assert "traceback" in error_ends[0] and error_ends[0]["traceback"], (
        "synthesized error test_end must carry the collection traceback"
    )

    starts = [e for e in all_events if e["event"] == "test_start" and e["id"] == error_ends[0]["id"]]
    assert len(starts) == 1, "synthesized error must have a matching test_start"

    good = [e for e in test_ends if e["id"].endswith("test_pass")]
    assert len(good) == 1 and good[0]["outcome"] == "pass", (
        "the sibling good module's own test must still run normally"
    )

    run_ends = [e for e in all_events if e["event"] == "run_end"]
    assert len(run_ends) == 1
    assert run_ends[0]["errored"] == 1
    assert run_ends[0]["passed"] == 1


def test_broken_test_module_error_id_uses_nodeid_not_location(pytester):
    """[JD2]: dedup/id resolution MUST use report.nodeid, not
    report.location (CollectReport has no .location on some pytest
    versions and using it would be a mis-attribution risk)."""
    pytester.makepyfile(
        test_broken="""
            raise RuntimeError("boom at import time")
        """
    )
    result = run_shim(pytester)
    error_ends = [e for e in events(result) if e["event"] == "test_end" and e["outcome"] == "error"]
    assert len(error_ends) == 1
    assert error_ends[0]["id"] == "test_broken.py"


def test_cascading_collect_failures_from_a_broken_package_produce_one_error_per_distinct_module(pytester):
    """A broken package __init__.py cascades into a separate failed
    CollectReport per module nested under it (verified empirically against
    real pytest 9.1.1: distinct nodeids, not a literal duplicate of the
    same id) -- each distinct nodeid gets exactly one synthesized error,
    never more than one per nodeid (the dedup guard's contract)."""
    pytester.makepyfile(
        **{
            "pkg/__init__": "import nonexistent_module_xyz_pr2b",
            "pkg/test_a": """
                def test_a():
                    assert True
            """,
            "pkg/test_b": """
                def test_b():
                    assert True
            """,
        }
    )
    result = run_shim(pytester)
    all_events = events(result)

    error_ends = [e for e in all_events if e["event"] == "test_end" and e["outcome"] == "error"]
    ids = [e["id"] for e in error_ends]
    assert len(ids) == len(set(ids)), f"each nodeid must be synthesized at most once, got {ids}"
    assert len(ids) == 2, f"expected one error per cascaded module, got {ids}"

    run_ends = [e for e in all_events if e["event"] == "run_end"]
    assert len(run_ends) == 1
    assert run_ends[0]["errored"] == 2


def test_collect_error_dedup_guard_never_double_synthesizes_the_same_nodeid(pytester):
    """Direct unit-level proof of the dedup guard itself (see design:
    "Dedup/scoping guard"), independent of whether a real pytest scenario
    happens to produce a literal duplicate nodeid: calling the plugin's own
    record_collect_error twice with the same nodeid must emit the
    synthesized error pair exactly once and increment run_end.errored only
    once."""
    import sys

    from conftest import PY_ROOT

    sys.path.insert(0, PY_ROOT)
    from pytestplugin import plugin as plugin_module

    class _FakeEmitter:
        def __init__(self):
            self.calls = []

        def emit(self, event_type, **fields):
            self.calls.append((event_type, fields))

    emitter = _FakeEmitter()
    state = plugin_module._RunState(
        emitter, stream=None, stdout_capture=None, stderr_capture=None, collectonly=False
    )

    state.record_collect_error("test_dup.py", "boom", collectonly=False)
    state.record_collect_error("test_dup.py", "boom again", collectonly=False)

    emitted_test_ends = [f for (t, f) in emitter.calls if t == "test_end"]
    assert len(emitted_test_ends) == 1, f"expected exactly one synthesized test_end, got {emitted_test_ends}"
    assert state._run_counts["errored"] == 1
