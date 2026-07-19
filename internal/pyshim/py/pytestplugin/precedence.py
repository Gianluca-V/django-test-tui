"""Shared outcome-aggregation precedence, used by both engines' NDJSON
emission paths: Django's ``result.NDJSONResult`` (folding subtest outcomes
into a parent ``test_end``) and the pytest plugin's 3-phase
setup/call/teardown aggregation (folding phase AND subtest outcomes into a
single ``test_end``).

Extracted out of ``result.py`` (see design: "Capture reuse") specifically so
it can be copied verbatim -- via the ``go:generate`` copy step in
``internal/pyshim/pytest_embed.go`` -- into ``py/pytestplugin/`` alongside
``protocol.py``/``capture.py``, instead of the pytest plugin re-implementing
(and risking drifting from) this precedence logic by hand. A Go byte-identity
test asserts the two copies never diverge.

Zero Django dependency, zero pytest dependency: pure stdlib, unit-testable
in isolation.
"""

#: Outcome aggregation precedence, lowest to highest, per design:
#: "error > fail > unexpected_success > skip > expected_failure > pass".
_OUTCOME_PRECEDENCE = [
    "pass",
    "expected_failure",
    "skip",
    "unexpected_success",
    "fail",
    "error",
]
_PRECEDENCE_INDEX = {name: i for i, name in enumerate(_OUTCOME_PRECEDENCE)}


def highest_precedence_outcome(outcomes):
    """Return the single outcome with the highest aggregation precedence
    among ``outcomes`` (a non-empty iterable of outcome strings)."""
    return max(outcomes, key=lambda o: _PRECEDENCE_INDEX[o])
