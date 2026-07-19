"""pytester coverage for task 2b.6 (design: "Known degraded-capture
boundary" / spec: "Capability: pytest-capture") -- each per-test capture
fixture that performs its own dup2 on fd 1/2 (capsys, capfd,
capsysbinary, capfdbinary) races the shim's own OS-level --capture=no
redirect; the DECISION is to document and accept this rather than detect
and disable the fixtures. This suite proves the accepted behavior
explicitly: every one of these tests still runs to completion and reports
its OWN outcome correctly (pass here -- each test asserts something
lenient about its own fixture, not about the shim's capture stream), never
a hang, crash, or corrupted/misattributed NDJSON stream. caplog is the
control case: it is logging-handler based (no fd/dup2 involvement at all)
and is asserted to behave completely normally, unaffected by the shim.
"""
from conftest import events, outcome_by_suffix, run_shim


def test_capture_fixtures_all_report_pass_and_stream_stays_clean(pytester):
    pytester.makepyfile(
        test_cap="""
            import logging
            import os
            import sys


            def test_capsys(capsys):
                print("via-print")
                capsys.readouterr()
                assert True


            def test_capsysbinary(capsysbinary):
                sys.stdout.buffer.write(b"bin-out\\n")
                capsysbinary.readouterr()
                assert True


            def test_capfd(capfd):
                os.write(1, b"fd-out\\n")
                capfd.readouterr()
                assert True


            def test_capfdbinary(capfdbinary):
                os.write(1, b"fd-bin-out\\n")
                capfdbinary.readouterr()
                assert True


            def test_caplog(caplog):
                with caplog.at_level(logging.INFO):
                    logging.getLogger(__name__).info("hi-from-caplog")
                assert "hi-from-caplog" in caplog.text


            def test_sibling_after_capture_fixtures_still_reports_normally():
                assert True
        """
    )
    result = run_shim(pytester)
    all_events = events(result)

    for name in (
        "test_capsys",
        "test_capsysbinary",
        "test_capfd",
        "test_capfdbinary",
        "test_caplog",
        "test_sibling_after_capture_fixtures_still_reports_normally",
    ):
        outcome = outcome_by_suffix(result, name)
        assert outcome["outcome"] == "pass", (
            f"{name} outcome = {outcome['outcome']!r}, want pass -- the fd race must degrade "
            "captured output, never a test's own reported outcome"
        )

    run_ends = [e for e in all_events if e["event"] == "run_end"]
    assert len(run_ends) == 1
    assert run_ends[0]["passed"] == 6
    assert run_ends[0]["failed"] == 0 and run_ends[0]["errored"] == 0

    assert result.returncode == 0, (
        f"expected a clean exit despite the documented fd race, got rc={result.returncode}\n"
        f"stdout:\n{result.stdout}\nstderr:\n{result.stderr}"
    )
