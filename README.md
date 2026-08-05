# django-test-tui

A fast, single-binary **terminal UI for running Python tests** — Django and pytest — with live results, full output capture, run history, and a built-in environment manager. Written in Go with [Bubble Tea](https://github.com/charmbracelet/bubbletea).

[![CI](https://github.com/Gianluca-V/django-test-tui/actions/workflows/ci.yml/badge.svg)](https://github.com/Gianluca-V/django-test-tui/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)
[![Go 1.23](https://img.shields.io/badge/Go-1.23-00ADD8.svg)](go.mod)
![Platforms: Windows | Linux](https://img.shields.io/badge/platforms-Windows%20%7C%20Linux-blue.svg)
[![Buy me a coffee](https://img.shields.io/badge/support-buy%20me%20a%20coffee-FF813F.svg)](#support-the-project)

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

No project handy? [`examples/sample-django`](examples/sample-django) is a
ready-to-run Django project (3 apps, 18 tests, Postgres via Docker Compose) that
exercises every feature — including a deliberate failure, error, and skip.

| Key            | Action                                             |
| -------------- | -------------------------------------------------- |
| `↑`/`↓`        | Move the cursor in the test tree                   |
| `space`        | Select / deselect a test, class, or module         |
| `enter`        | Expand / collapse the node under the cursor        |
| `/`            | Search / filter the test tree (esc clears)         |
| `z`            | Fold / unfold every app at once (find a test faster) |
| `r`            | Run the current selection                          |
| `c`            | Cancel the running suite                           |
| `f`            | Re-run only the failed tests                       |
| `shift+r`      | On the **Run** screen: re-run just the test under the cursor, whatever its outcome (put the cursor on a test row, not a group header) |
| `g`            | On the **Run** screen: group results under collapsible per-app headers (`space` folds a group) |
| `enter`        | Open the verbose detail pane for a test            |
| `y`            | Copy the current output (incomplete-run stderr, or the open verbose detail) to the clipboard — works over SSH via OSC52 |
| `tab` / `shift+tab` | Move focus between panels (tests ⇄ run/verbose/history/environment/settings) |
| `a` / `d`      | On the **Settings** panel: add / remove a test base class |
| `s`            | On the **Coverage** panel: cycle sort (worst-covered first ⇄ by path) |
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

django:
  # Override the management-command entrypoint filename. Defaults to manage.py;
  # if that's absent the tool also auto-detects a main.py that calls
  # execute_from_command_line. Set this only for a differently-named entrypoint.
  manage_py: main.py

  # Extra flags appended to `manage.py test`, e.g. --keepdb to reuse the test
  # database between runs. One token per entry.
  test_args:
    - --keepdb

  # Run the suite in parallel across worker processes -- a big speedup for
  # large suites. "auto" = one worker per CPU, or a positive integer. TRADEOFF:
  # in parallel mode Django replays each worker's results in the parent
  # process, so per-test timing arrives as 0 and per-test captured stdout/stderr
  # is untagged -- only outcomes, failure tracebacks, and the total stay
  # accurate (the Run screen shows a heads-up when parallel is on). Requires the
  # `tblib` package in your project's environment, or Django silently falls back
  # to serial.
  parallel: auto

coverage:
  # Measure line coverage: the Django run is wrapped in `python -m coverage
  # run`, and a post-run `coverage json` report is shown in the Coverage tab
  # (overall % + a sortable per-file breakdown, worst-covered first). Works with
  # parallel runs too (coverage --parallel-mode + combine). Requires the
  # `coverage` package in your project's environment.
  enabled: true

discovery:
  # Extra test base-class names. Django discovery is a static AST scan (it never
  # imports your project), so it treats a class as a test only if a DIRECT base
  # name contains "TestCase" (TestCase, APITestCase, ...). If your tests inherit
  # from a custom base whose name lacks "TestCase" (e.g. BaseServiceTest), the
  # scanner can't follow that base's inheritance across files — declare it here.
  # Supports multiple entries for projects mixing several bases.
  test_base_classes:
    - TestCase
    - BaseServiceTest

  # Directories the project adds to sys.path (e.g. a main.py doing
  # sys.path.append("BackEnd/apps")). Discovery computes each test module's
  # dotted id relative to the deepest matching source root, so ids match how
  # your project imports them ("users.tests", not "BackEnd.apps.users.tests")
  # and the run selection Django receives resolves instead of raising
  # "module 'BackEnd.apps' has no attribute 'users'". Leave empty for a
  # standard layout where manage.py sits at the import root.
  source_roots:
    - BackEnd/apps

# You don't have to hand-edit this: the in-app Settings panel (last tab) edits
# the engine, Django settings module + entrypoint, extra test flags, parallel
# workers, coverage on/off, discovery source roots + test base classes, a quick DB setup
# (Compose file/service + host/port, which generate a "database" profile with
# compose + tcp_wait providers), and the guided DB install — all auto-saved to a runner.local.yaml overlay next to
# this file. That overlay is merged on top of runner.yaml (granularly, so your
# hand-written profiles/providers are never clobbered), so your config and its
# comments are never touched. Commit runner.local.yaml to share it with your
# team, or add it to .gitignore to keep it personal. Discovery-affecting edits
# re-run discovery immediately; the rest apply on next launch.

environment:
  # Providers are defined once, by name, and referenced from profiles.
  providers:
    # Bring a Postgres container up before the run, tear it down after.
    - name: pg-container
      type: compose
      compose_file: docker-compose.test.yml
      services: [db]
    # Wait until the DB accepts connections before tests start.
    - name: wait-pg
      type: tcp_wait
      host: localhost
      port: 5432
    # Run migrations (anything Django/pytest doesn't already do for you).
    - name: migrate
      type: command
      setup: python manage.py migrate

  # Named profiles compose an interpreter, a settings module, an ordered list of
  # provider names, and static env injected into the test run.
  profiles:
    - name: docker-pg
      settings_module: myapp.settings.test
      env:
        - DATABASE_URL=postgres://postgres:postgres@localhost:5432/test
      providers: [pg-container, wait-pg, migrate]

  # Optional: if a required DB isn't running, print the exact install command
  # for you to run yourself. The tool never runs privileged commands. The
  # target is the selected profile's own tcp_wait provider -- and the prompt is
  # skipped entirely for profiles that start their own database (any profile
  # with a compose provider), since those are expected to be unreachable until
  # the container is up.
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
internal/ui           Bubble Tea screens (tree, run, verbose, history, coverage, settings, pickers)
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

## Support the project

This tool is free and MIT-licensed, and it always will be. If it saved you an
afternoon of squinting at dots, you can buy me a coffee — it goes straight to
keeping the issue tracker moving.

[![Invitame un café en cafecito.app](https://cdn.cafecito.app/imgs/buttons/button_2.svg)](https://cafecito.app/gianluca-v)

Payments go through Cafecito, which accepts Mercado Pago, credit/debit cards,
and bank transfer. Supporting is entirely optional and gets you no special
treatment in issues or pull requests — bug reports are worth just as much.

## Contributing

Contributions are welcome! Please read [CONTRIBUTING.md](CONTRIBUTING.md) and the
[Code of Conduct](CODE_OF_CONDUCT.md) first. For security issues, see
[SECURITY.md](SECURITY.md).

## License

[MIT](LICENSE) © Gianluca V.
