<!--
Thanks for contributing! Keep PRs focused and reviewable.
See CONTRIBUTING.md for conventions.
-->

## What & why

<!-- What does this change do, and what problem does it solve? Link any related issue. -->

Closes #

## How it was tested

<!-- Which tests did you add/run? Note if you ran the real Django/pytest/Docker e2e. -->

- [ ] `go test ./... -short`
- [ ] `go test ./... -race`
- [ ] `go vet ./...` and `gofmt -l .` clean
- [ ] `GOOS=linux go build ./...` and `CGO_ENABLED=0 go build ./...` OK
- [ ] Added/updated tests for the change (test-first)

## Checklist

- [ ] Follows [Conventional Commits](https://www.conventionalcommits.org/)
- [ ] No unrelated changes; PR stays reasonably small
- [ ] Docs updated if behavior/config changed
- [ ] No new runtime dependency; the binary stays CGO-free
