# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

The initial feature set. No versioned release has been tagged yet.

### Added

- **Django test engine** — discovery, execution, and live results via an embedded
  `DiscoverRunner`/`--testrunner` shim emitting a versioned NDJSON event stream.
- **pytest test engine** — the same experience via an embedded pytest plugin, with
  engine auto-detection and an interactive picker when a project uses both.
- **Test tree** — collapsible, windowed discovery view that scales to thousands of
  tests, with arbitrary selection (module/class/method) and a cancellable run.
- **Live results** — streaming per-test red/green with the full six-outcome model
  (pass/fail/error/skip/expected-failure/unexpected-success).
- **Verbose output** — a scrollable, searchable detail pane with full stdout/stderr
  and tracebacks, including output captured on passing tests.
- **Re-run failed** — re-run only the failed/errored/unexpectedly-passing tests.
- **Run history** — past runs persisted to a local SQLite database (pure-Go, no CGO).
- **Environment manager** — named profiles composing an interpreter and settings
  module, an ordered setup/teardown provider pipeline (command, script, and Docker
  Compose providers), a TCP readiness wait provider, and static connection-env
  injection into the run.
- **Guided database install** — detects a missing database and prints the exact
  per-OS install command for the user to run (never executes privileged commands).
- **Cross-platform** — a single CGO-free binary for Windows and Linux (Debian),
  with build-tagged process spawn/cancel that never leaks orphaned processes.

[Unreleased]: https://github.com/Gianluca-V/django-test-tui/commits/main
