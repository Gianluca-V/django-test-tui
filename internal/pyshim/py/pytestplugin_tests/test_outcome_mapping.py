"""pytester coverage for the pytest plugin's 3-phase -> 6-outcome mapping
(task 2a.1 / design: "Outcome mapping (pytest report -> 6-enum)"), run
against a REAL installed pytest via a real subprocess (see conftest.py's
run_shim -- pipe-based, not pytester's own file-based runpytest_subprocess,
see conftest.py's docstring for why) -- per the Judgment Day verdict, this
is the PRIMARY correctness mechanism for the outcome table, not a
hand-waved unit test against mocked reports.
"""
from conftest import outcome_by_suffix, run_shim


def test_pass_maps_to_pass(pytester):
    pytester.makepyfile(test_mod="""
        def test_it():
            assert 1 + 1 == 2
    """)
    result = run_shim(pytester)
    assert outcome_by_suffix(result, "test_it")["outcome"] == "pass"


def test_call_fail_maps_to_fail(pytester):
    pytester.makepyfile(test_mod="""
        def test_it():
            assert 1 == 2
    """)
    result = run_shim(pytester)
    assert outcome_by_suffix(result, "test_it")["outcome"] == "fail"


def test_setup_error_maps_to_error(pytester):
    pytester.makepyfile(test_mod="""
        import pytest

        @pytest.fixture
        def broken():
            raise RuntimeError("setup boom")

        def test_it(broken):
            pass
    """)
    result = run_shim(pytester)
    assert outcome_by_suffix(result, "test_it")["outcome"] == "error"


def test_teardown_error_after_passing_call_maps_to_error(pytester):
    pytester.makepyfile(test_mod="""
        import pytest

        @pytest.fixture
        def res():
            yield
            raise RuntimeError("teardown boom")

        def test_it(res):
            assert 1 + 1 == 2
    """)
    result = run_shim(pytester)
    ev = outcome_by_suffix(result, "test_it")
    assert ev["outcome"] == "error"
    assert isinstance(ev["duration_ms"], int)
    assert ev["duration_ms"] >= 0


def test_teardown_error_after_skipped_setup_maps_to_error_not_skip(pytester):
    """Spec scenario: a fixture raises pytest.skip() during its own setup,
    after an earlier dependency-chain fixture has already completed setup,
    and that earlier fixture's teardown then raises -- must be "error", not
    "skip"."""
    pytester.makepyfile(test_mod="""
        import pytest

        @pytest.fixture
        def outer():
            yield
            raise RuntimeError("outer teardown boom")

        @pytest.fixture
        def inner(outer):
            pytest.skip("inner setup skips")

        def test_it(inner):
            pass
    """)
    result = run_shim(pytester)
    assert outcome_by_suffix(result, "test_it")["outcome"] == "error"


def test_call_and_teardown_both_fail_aggregates_to_error_with_teardowns_traceback(pytester):
    pytester.makepyfile(test_mod="""
        import pytest

        @pytest.fixture
        def res():
            yield
            raise RuntimeError("teardown-boom-marker")

        def test_it(res):
            raise AssertionError("call-boom-marker")
    """)
    result = run_shim(pytester)
    ev = outcome_by_suffix(result, "test_it")
    assert ev["outcome"] == "error"
    traceback_text = ev.get("traceback", "")
    assert "teardown-boom-marker" in traceback_text
    assert "call-boom-marker" not in traceback_text


def test_plain_xfail_that_raises_maps_to_expected_failure(pytester):
    pytester.makepyfile(test_mod="""
        import pytest

        @pytest.mark.xfail(reason="known bug")
        def test_it():
            assert 1 == 2
    """)
    result = run_shim(pytester)
    assert outcome_by_suffix(result, "test_it")["outcome"] == "expected_failure"


def test_plain_skip_maps_to_skip(pytester):
    pytester.makepyfile(test_mod="""
        import pytest

        def test_it():
            pytest.skip("not relevant")
    """)
    result = run_shim(pytester)
    assert outcome_by_suffix(result, "test_it")["outcome"] == "skip"


def test_nonstrict_xpass_maps_to_unexpected_success(pytester):
    pytester.makepyfile(test_mod="""
        import pytest

        @pytest.mark.xfail(strict=False, reason="expected to fail but will pass")
        def test_it():
            assert 1 == 1
    """)
    result = run_shim(pytester)
    assert outcome_by_suffix(result, "test_it")["outcome"] == "unexpected_success"


def test_strict_xpass_maps_to_unexpected_success_not_fail(pytester):
    """The high-risk case Judgment Day flagged: a real failure and a
    strict-xpass-forced failure both report outcome=="failed" with no
    wasxfail -- only item.stash[xfailed_key]/.strict disambiguates them."""
    pytester.makepyfile(test_mod="""
        import pytest

        @pytest.mark.xfail(strict=True, reason="expected to fail but will pass")
        def test_it():
            assert 1 == 1
    """)
    result = run_shim(pytester)
    assert outcome_by_suffix(result, "test_it")["outcome"] == "unexpected_success"


def test_strict_xfail_that_genuinely_fails_still_maps_to_expected_failure_not_unexpected_success(
    pytester,
):
    """Triangulation for the strict-xpass disambiguation: a strict xfail
    marker whose call actually raises must NOT be misclassified as
    unexpected_success just because .strict is set -- _is_strict_xpass must
    also check call.excinfo is None."""
    pytester.makepyfile(test_mod="""
        import pytest

        @pytest.mark.xfail(strict=True, reason="known bug, still fails")
        def test_it():
            assert 1 == 2
    """)
    result = run_shim(pytester)
    assert outcome_by_suffix(result, "test_it")["outcome"] == "expected_failure"


def test_run_start_is_the_first_emitted_event(pytester):
    pytester.makepyfile(test_mod="""
        def test_it():
            assert True
    """)
    result = run_shim(pytester)
    from conftest import events

    all_events = events(result)
    assert all_events, "no NDJSON events captured at all"
    assert all_events[0]["event"] == "run_start"


def test_run_end_tallies_outcomes_across_a_mixed_run(pytester):
    pytester.makepyfile(test_mod="""
        def test_pass():
            assert True

        def test_fail():
            assert False
    """)
    result = run_shim(pytester)
    from conftest import events

    run_ends = [e for e in events(result) if e["event"] == "run_end"]
    assert len(run_ends) == 1
    assert run_ends[0]["passed"] == 1
    assert run_ends[0]["failed"] == 1
