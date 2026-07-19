"""Shared subprocess-invocation wiring for the pytestplugin pytester test
suite.

Deliberately kept a SIBLING of py/pytestplugin/ (not nested inside it) so
the embedded plugin package (py/pytestplugin/, shipped via
pyshim.ExtractPytest()) never contains test files -- mirrors how py/tests
sits alongside py/runnershim/ rather than inside it (see embed.go's
shimFS / pytest_embed.go's pytestShimFS doc comments).

Run with (from internal/pyshim/py/, using an interpreter with pytest +
pytest-subtests installed):
    pytest pytestplugin_tests -v

Why plain subprocess.run(..., stdout=PIPE) instead of pytester's own
runpytest_subprocess(): confirmed by direct repro (faulthandler thread-dump
diagnosis) that pytester's Pytester.run() -- which redirects the child's
stdout/stderr to real FILES on disk, not pipes -- deadlocks this plugin's
capture.OutputCapture.stop() on Windows: the background drain thread's
blocking os.read() on the internal pipe never observes EOF once the
plugin's own fd-1/fd-2 dup2 dance interacts with a file-backed (not
pipe-backed) process stdout. The SAME plugin, invoked with a real OS PIPE
for stdout (exactly how internal/runner.Spawn() invokes it via Go's
os/exec, and exactly how TestDjangoE2E_RealShimAgainstRealDjangoProject
already proves capture.py's fd1/fd2 dance works on this Windows host) never
hangs -- confirmed by an isolated subprocess.Popen(..., stdout=PIPE) repro.
This is a pytester-harness limitation on Windows, not a production defect;
using plain subprocess.run with a real pipe here is MORE faithful to
production than pytester's own runner, not a workaround.
"""
import json
import os
import subprocess
import sys
from pathlib import Path

import pytest

pytest_plugins = ["pytester"]

#: internal/pyshim/py -- the directory CONTAINING the pytestplugin package
#: -- must be on PYTHONPATH for the subprocess pytest runs run_shim()
#: spawns to `import pytestplugin.plugin` via "-p pytestplugin.plugin".
#: Production wires the equivalent path via
#: engine.PytestInvocation.Env()'s PYTHONPATH patch (pointing at
#: pyshim.ExtractPytest()'s extracted temp dir instead of this source
#: tree) -- see internal/engine/pytest.go.
PY_ROOT = str(Path(__file__).resolve().parent.parent)

#: Bounded wall-clock budget for a single shim invocation. A real hang (as
#: opposed to a slow-but-finite run) fails the test loudly via
#: subprocess.TimeoutExpired instead of blocking the suite forever.
_TIMEOUT_SECONDS = 30


def run_shim(pytester_fixture, *extra_args, collect_only=False):
    """Invoke pytest as a REAL subprocess with (close to) the exact fixed
    argv shape engine.PytestInvocation.Args() produces (see
    internal/engine/pytest.go / internal/engine/pytest_test.go), inside the
    `pytester` fixture's scratch project directory -- these tests exercise
    the plugin under the SAME invocation contract production uses, not
    just its hook functions called directly in isolation."""
    env = os.environ.copy()
    env["PYTHONPATH"] = PY_ROOT
    env["PYTEST_ADDOPTS"] = ""  # matches PytestInvocation.Env()'s blanking

    args = [
        sys.executable, "-m", "pytest",
        "-o", "addopts=",
        "-p", "pytestplugin.plugin",
        "--capture=no",
        "-p", "no:terminalreporter",
        "--continue-on-collection-errors",
    ]
    if collect_only:
        args.append("--collect-only")
    args.append("-q")
    args.extend(extra_args)

    return subprocess.run(
        args,
        cwd=str(pytester_fixture.path),
        env=env,
        stdin=subprocess.DEVNULL,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        timeout=_TIMEOUT_SECONDS,
        close_fds=True,
    )


def events(result):
    """Parse NDJSON events from a subprocess.CompletedProcess's captured
    stdout, skipping any non-JSON lines (pytest startup banners/warnings
    that may still slip through despite -p no:terminalreporter)."""
    out = []
    for line in result.stdout.splitlines():
        line = line.strip()
        if not line:
            continue
        try:
            out.append(json.loads(line))
        except ValueError:
            continue
    return out


def test_ends(result):
    return [e for e in events(result) if e["event"] == "test_end"]


def outcome_by_suffix(result, suffix):
    """Look up a single test_end's outcome by nodeid suffix (e.g. a
    function name), asserting exactly one match -- fails loudly on an
    unexpected count instead of silently indexing [0] into an empty/
    ambiguous list."""
    matches = [e for e in test_ends(result) if e["id"].endswith(suffix)]
    assert len(matches) == 1, (
        f"expected exactly one test_end ending in {suffix!r}, got {len(matches)}: {matches}\n"
        f"full stdout:\n{result.stdout}\nfull stderr:\n{result.stderr}"
    )
    return matches[0]
