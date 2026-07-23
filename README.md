# django-test-tui

A fast, single-binary **terminal UI for running Python tests** — Django and pytest — with live results, full output capture, run history, and a built-in environment manager. Written in Go with [Bubble Tea](https://github.com/charmbracelet/bubbletea).

[![CI](https://github.com/Gianluca-V/django-test-tui/actions/workflows/ci.yml/badge.svg)](https://github.com/Gianluca-V/django-test-tui/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)
[![Go 1.23](https://img.shields.io/badge/Go-1.23-00ADD8.svg)](go.mod)
![Platforms: Windows | Linux](https://img.shields.io/badge/platforms-Windows%20%7C%20Linux-blue.svg)

> `manage.py test` prints one dot per test, hides captured output on pass, has no
> machine-readable discovery, and no re-run-failed. This gives you a real feedback
> loop instead: pick the tests you're working on, watch them go red/green live,
> read full tracebacks, and re-run just the failures.

---

## Highlights

- **Two engines, one experience.** Runs **Django** (`manage.py test`) and **pytest**
  through a single internal event protocol — the UI, live results, history, and
  everything else work identically for both. The engine is auto-detected, or you
  pick it when a project uses both.
- **Live per-test results.** Streaming red/green as tests run, a navigable
  collapsible test tree (scales to thousands of tests), and a cancellable run.
- **Full output, even on pass.** A scrollable, searchable detail pane with the
  complete stdout/stderr and tracebacks — including output captured on tests that
  passed, which Django normally throws away.
- **Re-run failed.** One key re-runs only the tests that failed, errored, or
  unexpectedly passed.
- **Run history.** Past runs persisted locally (pure-Go SQLite, no CGO).
- **Environment manager.** Named profiles that select the Python interpreter and
  settings module, run setup/teardown **providers** (shell commands, scripts, or a
  **Docker Compose** stack) around your tests, wait for a service to be ready, and
  inject connection env (e.g. `DATABASE_URL`) into the run.
- **Single static binary.** No CGO, no runtime dependencies of its own. One
  executable on **Windows and Linux (Debian)**.

## Requirements

- The **binary** has no runtime dependencies.
- Your **project** provides its own Python + test framework (Django and/or pytest)
  in a virtualenv — the tool discovers and drives it, and never modifies your
  project's files.
- Optional features: **Docker** + **Docker Compose** (for the Compose provider and
  containerized databases).

## Installation

### From source (Go 1.23+)

```sh
go install github.com/gianluca-v/django-test-tui/cmd/runner@latest
```

### Build locally

```sh
git clone https://github.com/Gianluca-V/django-test-tui.git
cd django-test-tui
go build -o runner ./cmd/runner      # produces ./runner (or runner.exe on Windows)
```

The build is CGO-free, so cross-compilation is trivial:

```sh
GOOS=linux   GOARCH=amd64 CGO_ENABLED=0 go build -o runner       ./cmd/runner
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -o runner.exe   ./cmd/runner
```

## Quick start

From the root of a Django or pytest project (with your virtualenv present):

```sh
runner
```

The tool detects the project and engine, discovers the tests, and opens the TUI.

| Key            | Action                                             |
| -------------- | -------------------------------------------------- |
| `↑`/`↓`        | Move the cursor in the test tree                   |
| `space`        | Select / deselect a test, class, or module         |
| `→`/`←`        | Expand / collapse                                  |
| `r`            | Run the current selection                          |
| `c`            | Cancel the running suite                           |
| `f`            | Re-run only the failed tests                       |
| `enter`        | Open the verbose detail pane for a test            |
| `tab`          | Switch screens (tests / run / verbose / history)   |
| `?`            | Toggle help                                        |
| `q` / `ctrl+c` | Quit                                               |

## Configuration

Configuration is optional — with no config file the tool auto-detects everything.
For anything beyond the defaults, add a `runner.yaml` at your project root:

```yaml
# Select the engine explicitly (otherwise auto-detected; a project with both
# manage.py and a real pytest config is asked interactively).
project:
  engine: pytest            # django | pytest

environment:
  # Named profiles compose an interpreter, a settings module, an ordered list of
  # setup/teardown providers, and static env injected into the test run.
  profiles:
    - name: docker-pg
      settings_module: myapp.settings.test
      env:
        DATABASE_URL: postgres://postgres:postgres@localhost:5432/test
      providers:
        # Bring a Postgres container up before the run, tear it down after.
        - type: compose
          file: docker-compose.test.yml
          services: [db]
        # Wait until the DB accepts connections before tests start.
        - type: tcp_wait
          host: localhost
          port: 5432
        # Run migrations (anything Django/pytest doesn't already do for you).
        - type: command
          command: python manage.py migrate

  # Optional: if a required DB isn't running, print the exact install command
  # for you to run yourself. The tool never runs privileged commands.
  install:
    enabled: true
    engine: postgres
```

Providers run in order on setup and in **reverse** order on teardown; a Compose
provider always tears its containers down — including if you cancel mid-startup.
The environment manager provisions the database **server** and injects the
connection env; your test framework's own machinery (Django's `setup_databases()`,
pytest-django) still owns the test database itself.

## How it works

The engine differences are normalized into one versioned **NDJSON event stream**
emitted by a small Python shim that ships *inside* the binary and is injected into
your test run without touching your project:

- **Django** — a `DiscoverRunner` subclass wired in via `--testrunner`.
- **pytest** — a local plugin injected with `-p`.

Both emit the same events (`run_start`, `test_start`, `stdout`/`stderr`,
`test_end`, `run_end`, …), so the Go side — discovery, live results, verbose
capture, history — is completely engine-agnostic. Process spawning and
cancellation are build-tagged per OS (Windows Job Objects / Linux process groups)
so cancelling a run never leaks orphaned processes.

```
cmd/runner            entrypoint / composition root
internal/engine       engine abstraction (Django, pytest) + detection
internal/pyshim       embedded Python shims + the NDJSON protocol & decoder
internal/discovery    test-tree discovery + interpreter/project resolution
internal/runner       cross-platform process spawn/cancel
internal/orchestration provider model + pipeline (command/script/compose/tcp_wait)
internal/config       runner.yaml schema
internal/persistence  SQLite run history
internal/dbinstall    guided (never-executed) DB install commands
internal/ui           Bubble Tea screens (tree, run, verbose, history, pickers)
```

## Development

Requires Go 1.23+. See [CONTRIBUTING.md](CONTRIBUTING.md) for the full workflow.

```sh
go test ./... -short          # fast unit + component tests (no subprocesses)
go test ./... -race           # full suite incl. real Django/pytest/Docker e2e
go vet ./... && gofmt -l .
```

Tests that spawn real subprocesses, Docker, or a database are **`-short`-skippable**
and gated on the relevant tool being available. Linux runtime behavior is validated
in CI and can be reproduced locally via WSL.

## Contributing

Contributions are welcome! Please read [CONTRIBUTING.md](CONTRIBUTING.md) and the
[Code of Conduct](CODE_OF_CONDUCT.md) first. For security issues, see
[SECURITY.md](SECURITY.md).

## License

[MIT](LICENSE) © Gianluca V.
