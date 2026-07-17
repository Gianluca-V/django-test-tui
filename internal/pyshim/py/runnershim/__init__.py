"""NDJSON test-runner shim, injected into a Django project via PYTHONPATH.

This package is intentionally split so the Django-dependent entrypoint
(``runner.NDJSONRunner``, which subclasses
``django.test.runner.DiscoverRunner``) is the *only* module that imports
Django. Every other module (``protocol``, ``capture``, ``result``) has zero
Django dependency and is unit-testable with plain ``unittest`` against a
synthetic in-memory test suite, independent of a real Django project.

Nothing here is imported eagerly by this ``__init__`` module, so importing
``runnershim`` (or any of its non-Django submodules) never requires Django
to be installed.
"""
