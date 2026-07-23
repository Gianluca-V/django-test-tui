# Contributing to django-test-tui

Thanks for your interest in contributing! This document explains how to get set
up, the conventions the project follows, and how to get a change merged.

By participating you agree to abide by our [Code of Conduct](CODE_OF_CONDUCT.md).

## Getting started

### Prerequisites

- **Go 1.23+** (the module targets `go 1.23`; do not require a newer toolchain).
- A **Python** interpreter (3.10+) with **Django** and/or **pytest** available in a
  virtualenv — only needed to run the real end-to-end tests.
- Optional: **Docker** + **Docker Compose** for the Compose/database e2e tests.
- Optional: **WSL** (on Windows) to reproduce the Linux runtime behavior locally.

### Build and run

```sh
git clone https://github.com/Gianluca-V/django-test-tui.git
cd django-test-tui
go build ./...
go run ./cmd/runner        # run against a Django/pytest project
```

## Project layout

See the "How it works" section of the [README](README.md#how-it-works) for the
package map. The important boundaries:

- `internal/ui` depends on interfaces, and **nothing depends on `internal/ui`**.
- `internal/pyshim` and `internal/config` are leaf packages.
- The engine differences live behind `internal/engine`; the rest of the code is
  engine-agnostic and speaks the NDJSON protocol.

## Testing

This project is developed **test-first** and the test suite is its primary safety
net. Tests are organized in tiers:

| Command | What it runs |
| --- | --- |
| `go test ./... -short` | Fast unit + component tests. No subprocesses, no network, no Docker. This is what runs on every push. |
| `go test ./... -race` | The full suite, including real Django/pytest/Docker/Postgres end-to-end tests. |
| `go test ./... -run TestX -count=1` | A single test, uncached (use `-count=1` when you need a genuinely fresh run — e.g. Docker e2e). |

Conventions:

- **Write the test first.** New behavior comes with a failing test that then passes.
- **Table-driven tests** for pure logic; **teatest** for Bubble Tea models; **pytester**
  for the pytest plugin.
- **Gate heavy tests.** Anything that spawns a real subprocess, uses Docker, or
  needs a database must be **`-short`-skippable** and check that its dependency is
  available (`docker info`, an interpreter, etc.) — never fail the fast suite when
  a tool is absent.
- **Clean up.** Real Docker/DB tests use unique names and remove their containers,
  even on failure. Don't leak state between tests.
- **Cross-platform.** The runner supports Windows and Linux (Debian). Keep
  OS-specific code behind build tags and prefer the portable path.

Before opening a PR, make sure the full gate is green:

```sh
go build ./...
go vet ./...
gofmt -l .                                   # must print nothing
go test ./... -race -timeout 600s
GOOS=linux GOARCH=amd64 go build ./...        # cross-compile check
CGO_ENABLED=0 go build ./...                  # the binary must stay CGO-free
```

## Commit and PR conventions

- **[Conventional Commits](https://www.conventionalcommits.org/):** `feat(ui): ...`,
  `fix(runner): ...`, `test(...): ...`, `docs: ...`, `refactor(...): ...`, `chore: ...`.
- **Small, reviewable commits.** Keep a change focused; split unrelated work.
- **Keep PRs reviewable.** Large changes are split into a chain of stacked PRs, each
  around 400 changed lines where practical, with tests included alongside the code
  they cover.
- Fill in the pull request template and describe how you tested the change.
- Do **not** add co-author or AI-attribution trailers to commits.

## Reporting bugs and requesting features

Use the GitHub issue templates:

- **Bug report** — include your OS, Go version, engine (Django/pytest), the
  `runner.yaml` (if any), and the exact steps to reproduce.
- **Feature request** — describe the problem you're trying to solve, not just the
  solution.

For anything security-sensitive, follow [SECURITY.md](SECURITY.md) instead of
opening a public issue.

## License

By contributing, you agree that your contributions will be licensed under the
project's [MIT License](LICENSE).
