"""pytester coverage for pytest-subtests integration (task 2a.3 / design:
"Composition with pytest-subtests") -- SubTestReport-first routing and
parametrize independence, against a REAL installed pytest + pytest-subtests.
"""
from conftest import events, outcome_by_suffix, run_shim


def test_subtests_emit_subtest_end_and_precedence_folds_into_parent(pytester):
    pytester.makepyfile(test_mod="""
        def test_it(subtests):
            for value in (1, 2, 3):
                with subtests.test(value=value):
                    assert value != 2
    """)
    result = run_shim(pytester)
    all_events = events(result)

    subtest_ends = [e for e in all_events if e["event"] == "subtest_end"]
    assert len(subtest_ends) == 3
    outcomes = [s["outcome"] for s in subtest_ends]
    assert outcomes.count("pass") == 2
    assert outcomes.count("fail") == 1

    test_end_events = [e for e in all_events if e["event"] == "test_end"]
    assert len(test_end_events) == 1, "one parent test_start/test_end pair, not one per subtest"

    parent = outcome_by_suffix(result, "test_it")
    # value=2 fails -> highest-precedence outcome among {pass, fail, pass}
    # is "fail", so the parent test_end must report "fail" -- same
    # composition rule as runnershim's unittest-subTest path.
    assert parent["outcome"] == "fail"


def test_subtest_ids_are_distinct_and_prefixed_by_the_parent_nodeid(pytester):
    pytester.makepyfile(test_mod="""
        def test_it(subtests):
            for value in (1, 2):
                with subtests.test(value=value):
                    assert True
    """)
    result = run_shim(pytester)
    subtest_ends = [e for e in events(result) if e["event"] == "subtest_end"]

    assert len(subtest_ends) == 2
    subtest_ids = {s["subtest_id"] for s in subtest_ends}
    assert len(subtest_ids) == 2, f"subtest ids must be distinct, got {subtest_ids}"
    parent_ids = {s["parent_id"] for s in subtest_ends}
    assert len(parent_ids) == 1
    (parent_id,) = parent_ids
    for sid in subtest_ids:
        assert sid.startswith(parent_id)


def test_parametrize_cases_are_independent_no_subtest_end(pytester):
    pytester.makepyfile(test_mod="""
        import pytest

        @pytest.mark.parametrize("value", [1, 2, 3])
        def test_it(value):
            assert value > 0
    """)
    result = run_shim(pytester)
    all_events = events(result)

    test_end_events = [e for e in all_events if e["event"] == "test_end"]
    subtest_end_events = [e for e in all_events if e["event"] == "subtest_end"]

    assert len(test_end_events) == 3, "each parametrize case is its own independent test_end"
    assert subtest_end_events == [], "parametrize must never emit subtest_end"

    ids = {e["id"] for e in test_end_events}
    assert len(ids) == 3, f"parametrize ids must be distinct, got {ids}"


def test_own_call_failure_outside_subtests_competes_with_subtest_outcomes(pytester):
    """design: "A test whose own call phase also fails outside any subtest
    block has that fail compared against the subtests' outcomes." """
    pytester.makepyfile(test_mod="""
        def test_it(subtests):
            with subtests.test(value=1):
                assert True
            assert 1 == 2
    """)
    result = run_shim(pytester)
    all_events = events(result)

    subtest_ends = [e for e in all_events if e["event"] == "subtest_end"]
    assert len(subtest_ends) == 1
    assert subtest_ends[0]["outcome"] == "pass"

    parent = outcome_by_suffix(result, "test_it")
    assert parent["outcome"] == "fail"
