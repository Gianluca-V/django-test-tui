"""Django ``--testrunner`` entrypoint: ``NDJSONRunner``.

This is the ONLY module in this package with a hard Django dependency (it
subclasses ``django.test.runner.DiscoverRunner``). It is injected into a
target Django project via PYTHONPATH + ``--testrunner=<pkg>.NDJSONRunner``
(see the Go-side ``pyshim.Extract`` / ``pyshim.BuildPYTHONPATH`` /
``pyshim.TestRunnerArg``); it is never imported by ``protocol``/
``capture``/``result``, so those remain importable and unit-testable
without Django installed.

NOTE (PR1a scope): this module is written to satisfy the design but is
NOT exercised by this repo's test suite -- Django is not a dependency of
this Go-tooling repository, and this environment has neither Django nor
a target Django project available to run it against. It will be
integration-verified in a later PR once ``internal/runner`` (PR1b) can
actually spawn ``python manage.py test --testrunner=...`` against a real
fixture Django project. The event-protocol and capture-pipeline logic it
delegates to (``result.NDJSONResult``, ``capture.OutputCapture``,
``protocol.EventEmitter``) IS fully unit-tested (see ../tests/).
"""
import os

from django.test.runner import DiscoverRunner

from .capture import OutputCapture
from .protocol import EventEmitter
from .result import NDJSONResult


class NDJSONRunner(DiscoverRunner):
    """Django test runner that streams the full NDJSON event protocol on a
    dup'd copy of the real stdout, while redirecting fd 1/2 into the
    capture pipeline for the run's lifetime. Never mutates the target
    project."""

    def run_tests(self, test_labels, extra_tests=None, **kwargs):
        # Reserve a private descriptor for protocol writes before anything
        # else touches stdout, and emit run_start as the very first action
        # -- before build_suite()/setup_databases() -- per design, so the
        # Go-side startup-timeout window covers only interpreter/Django
        # import and shim startup, never migrations.
        ndjson_fd = os.dup(1)
        ndjson_stream = os.fdopen(ndjson_fd, "w", buffering=1, closefd=True)
        emitter = EventEmitter(ndjson_stream)

        stdout_capture = OutputCapture(emitter, event_type="stdout", target_fd=1)
        stderr_capture = OutputCapture(emitter, event_type="stderr", target_fd=2)
        stdout_capture.start()
        stderr_capture.start()

        emitter.emit("run_start")

        try:
            suite = self.build_suite(test_labels, extra_tests)
            # suite_built is emitted immediately after build_suite()
            # completes and before setup_databases(), giving the UI an
            # authoritative total once the suite is actually built.
            emitter.emit("suite_built", total=suite.countTestCases())

            if hasattr(self, "get_databases"):
                databases = self.get_databases(suite)
                old_config = self.setup_databases(aliases=databases)
            else:  # pragma: no cover - older Django API fallback
                old_config = self.setup_databases()

            # The resultclass hook only tracks the current test id for
            # capture tagging and contributes outcome/traceback data; the
            # OS-level capture pipeline is the single mechanism owning
            # stdout/stderr buffering (see capture.py / result.py).
            self.resultclass = lambda *args, **kw: NDJSONResult(
                emitter,
                stdout_capture=stdout_capture,
                stderr_capture=stderr_capture,
            )

            result = self.run_suite(suite)
            self.teardown_databases(old_config)

            emitter.emit(
                "run_end",
                passed=self._passed_count(result),
                failed=len(getattr(result, "failures", [])),
                errored=len(getattr(result, "errors", [])),
                skipped=len(getattr(result, "skipped", [])),
                expected_failures=len(getattr(result, "expectedFailures", [])),
                unexpected_successes=len(getattr(result, "unexpectedSuccesses", [])),
            )

            return self.suite_result(suite, result)
        finally:
            stdout_capture.stop()
            stderr_capture.stop()
            ndjson_stream.close()

    @staticmethod
    def _passed_count(result):
        failing = (
            len(getattr(result, "failures", []))
            + len(getattr(result, "errors", []))
            + len(getattr(result, "skipped", []))
            + len(getattr(result, "expectedFailures", []))
            + len(getattr(result, "unexpectedSuccesses", []))
        )
        return max(0, getattr(result, "testsRun", 0) - failing)
