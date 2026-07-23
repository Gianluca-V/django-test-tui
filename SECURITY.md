# Security Policy

## Reporting a Vulnerability

Please **do not** open a public issue for security vulnerabilities.

Report them privately by email to **vespe.gianluca@gmail.com**, or via GitHub's
[private vulnerability reporting](https://github.com/Gianluca-V/django-test-tui/security/advisories/new).

Please include:

- A description of the vulnerability and its impact.
- Steps to reproduce (a minimal `runner.yaml` / project if relevant).
- Your environment (OS, Go version, engine).

You can expect an initial acknowledgment within a few days. Once the issue is
confirmed and fixed, we'll credit you in the release notes unless you prefer to
remain anonymous.

## Supported Versions

This project is pre-1.0. Security fixes are applied to the `main` branch. Once
tagged releases exist, the latest minor release will receive security fixes.

## Security Model

A few properties are worth knowing when assessing risk:

- **The runner never modifies your project.** The embedded Python shims are
  extracted to a temporary directory and injected via `PYTHONPATH`; nothing is
  written into your source tree.
- **The runner never runs privileged commands.** The optional *guided database
  install* feature **detects** a missing database and **prints** the exact
  privileged install command for you to run yourself — it never invokes
  `sudo`/UAC or executes an elevated install. This is enforced structurally (a
  test asserts the relevant package imports no process-execution APIs).
- **`runner.yaml` is treated as untrusted-ish.** Because it is committed to the
  repository, provider/engine selectors are validated against closed enums and
  fixed command tables — a config file cannot inject an arbitrary command into a
  privileged path.
- **Providers run commands you configure.** Command/script providers execute the
  commands you put in `runner.yaml`, with your own privileges — treat a project's
  `runner.yaml` the same way you'd treat any build script before running it.

If you find a way to violate any of the first three properties, that's a security
bug — please report it.
