"""pytester coverage for task 2a.5 [JD4]/[JD6]: collectonly-gating both
directions (suite_built absent on collect-only, collect_item/collect_finish
absent on a normal run) plus suite_built.total read post-deselection.
"""
from conftest import events, run_shim


def test_suite_built_absent_and_collect_finish_present_on_collect_only(pytester):
    pytester.makepyfile(test_mod="""
        def test_a():
            assert True

        def test_b():
            assert True
    """)
    result = run_shim(pytester, collect_only=True)
    all_events = events(result)

    assert [e for e in all_events if e["event"] == "suite_built"] == [], (
        "suite_built must never leak into a --collect-only pass"
    )
    finishes = [e for e in all_events if e["event"] == "collect_finish"]
    assert len(finishes) == 1
    assert finishes[0]["total"] == 2

    items = [e for e in all_events if e["event"] == "collect_item"]
    assert len(items) == 2


def test_collect_item_and_collect_finish_absent_on_a_normal_run(pytester):
    pytester.makepyfile(test_mod="""
        def test_a():
            assert True
    """)
    result = run_shim(pytester)
    all_events = events(result)

    assert [e for e in all_events if e["event"] == "collect_item"] == [], (
        "collect_item must never leak into a normal run pass"
    )
    assert [e for e in all_events if e["event"] == "collect_finish"] == [], (
        "collect_finish must never leak into a normal run pass"
    )
    built = [e for e in all_events if e["event"] == "suite_built"]
    assert len(built) == 1
    assert built[0]["total"] == 1


def test_suite_built_total_is_read_after_deselection_not_before(pytester):
    """[JD6]: pytest_collection_modifyitems is registered trylast=True so it
    runs AFTER pytest's own -k deselection has trimmed items -- suite_built
    must report the POST-deselection count (2), never the pre-deselection
    count (3)."""
    pytester.makepyfile(test_mod="""
        def test_keep_one():
            assert True

        def test_keep_two():
            assert True

        def test_drop_me():
            assert True
    """)
    result = run_shim(pytester, "-k", "keep")
    all_events = events(result)

    built = [e for e in all_events if e["event"] == "suite_built"]
    assert len(built) == 1
    assert built[0]["total"] == 2

    test_end_events = [e for e in all_events if e["event"] == "test_end"]
    assert len(test_end_events) == 2
    ids = {e["id"] for e in test_end_events}
    assert all("keep" in i for i in ids)
