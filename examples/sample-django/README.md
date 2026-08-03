# Sample Django project

A small, self-contained Django project for exercising **django-test-tui**
locally — three apps, six tests each (18 total), backed by a Postgres you can
bring up with the bundled Docker Compose file.

It exists so you can try every feature of the runner (live results, tracebacks,
re-run-failed, profiles, Compose provider, parallel, coverage) without pointing
the binary at a real codebase.

## What's inside

| App        | Model     | Tests | What it demonstrates                                             |
| ---------- | --------- | ----- | ---------------------------------------------------------------- |
| `catalog`  | `Product` | 6     | All green, output captured on a **passing** test, one slow test   |
| `orders`   | `Order`   | 6     | One **failure** with a real assertion traceback                   |
| `accounts` | `Profile` | 6     | One **error** (uncaught exception) and one **skipped** test       |

Between the three apps the suite produces every outcome the TUI renders — pass,
fail, error, skip — so nothing in the UI is left untested.

The failure and the error are intentional. To make the suite fully green
(the skip stays a skip), set:

```sh
DEMO_ALL_GREEN=1
```

## Setup

```sh
cd examples/sample-django

python -m venv .venv
.venv/Scripts/activate          # Windows
# source .venv/bin/activate     # Linux

pip install -r requirements.txt
```

**This step is not optional.** The runner resolves the interpreter in the order
`.venv` → Poetry → Pipenv → system `python`, and discovery is a static AST scan
that never imports your code — so a missing virtualenv still shows you all 18
tests in the tree, and only *fails at run time* with:

```
incomplete run: the process ended before run_end was received
```

That message means the Python process died before emitting anything; press `y`
to copy the captured stderr, which will name the real cause (here, `manage.py`
raising `ImportError: Couldn't import Django`).

The directory must be named `.venv` for auto-detection. Anywhere else, point at
it explicitly with `interpreter.path` in `runner.yaml`.

`requirements.txt` includes `tblib` (needed by `--parallel`) and `coverage`
(needed by the Coverage tab), so both optional features work out of the box.

## Run it

Start the TUI from this directory:

```sh
runner
```

It detects the Django engine, discovers the 18 tests, and asks which
environment profile to use:

- **`postgres-compose`** — brings the Compose Postgres up, waits for port 55432,
  runs the suite, and tears the container down afterwards. Needs Docker.
- **`postgres-local`** — assumes the sample database is already reachable and
  only waits for the port. No Docker involved.

> If you generated a `runner.local.yaml` from the Settings panel's quick DB
> setup, **it replaces the two profiles above** (the overlay's profile and
> provider lists override the base ones wholesale, not field by field). Delete
> it to go back to the shipped profiles.

If nothing is listening and no container can start, the guided-install
pre-flight prints the Postgres install command for your OS (it never runs
privileged commands itself).

### Without the TUI

```sh
docker compose up -d
python manage.py test
docker compose down
```

## Trying the optional features

Toggle them from the in-app **Settings** panel (which writes a
`runner.local.yaml` overlay), or edit the matching block in `runner.yaml`:

| Feature      | Config                     | Default | What to look for                                                        |
| ------------ | -------------------------- | ------- | ----------------------------------------------------------------------- |
| **Coverage** | `coverage.enabled`         | **on**  | A **Coverage** tab with the total % and a per-file breakdown            |
| **Parallel** | `django.parallel: auto`    | off     | Faster wall clock; the run screen warns that per-test timing/output degrade |

Coverage is **opt-in per project** — it does nothing unless `coverage.enabled`
is true, so an empty Coverage tab almost always means the flag is off rather
than a missing package. Note that toggling it in Settings applies on the **next
launch**, not the current one.

The slow test in `catalog` (1.5s) makes the parallel speedup visible, and the
models carry deliberately un-exercised branches so the coverage report shows
something other than 100%.

## Database

`config/settings.py` reads the connection from the environment, defaulting to
the Compose values:

| Variable            | Default     |
| ------------------- | ----------- |
| `POSTGRES_DB`       | `sampledb`  |
| `POSTGRES_USER`     | `sample`    |
| `POSTGRES_PASSWORD` | `sample`    |
| `POSTGRES_HOST`     | `127.0.0.1` |
| `POSTGRES_PORT`     | `55432`     |

The Compose service keeps its data directory in `tmpfs`, so repeated runs are
fast and nothing is left on disk when the container goes away.

**Why 55432 and not 5432?** Because a Postgres installed on the machine usually
owns 5432 already — and on Windows a second listener on that port is allowed
rather than refused. The container starts and reports healthy, but connections
from the host land on the *local* server, which has no `sample` role, so the
run dies with `authentication failed for user "sample"`. The non-standard port
removes the collision entirely.
