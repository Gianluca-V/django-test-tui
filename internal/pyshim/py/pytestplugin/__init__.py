"""Embedded pytest plugin, injected into a target project via
``pyshim.ExtractPytest()`` + ``-p <pkg>.plugin`` (mirrors ``runnershim``'s
PYTHONPATH-injection pattern -- see ``pyshim.Extract()`` /
``pyshim.ExtractNamed`` / ``engine.PytestInvocation``).

``protocol.py``, ``capture.py``, and ``precedence.py`` in this package are
NOT hand-maintained here -- they are byte-identical generated copies of
``runnershim``'s modules of the same name, produced by the
``go:generate`` copy step in ``internal/pyshim/pytest_embed.go`` and
guarded by a Go byte-identity test. Only ``plugin.py`` (the pytest hook
implementations) is unique to this package.

Nothing here is imported eagerly by this ``__init__`` module.
"""
