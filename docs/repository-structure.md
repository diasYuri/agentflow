# Repository structure

The repository is organized around the dependency direction `core -> ports`,
`app -> core`, and `adapters -> ports/core`. Binary composition stays in
`cmd/`; delivery surfaces such as the CLI, daemon, TUI, web server, and Slack
integration remain outside the domain packages.

## Current boundaries

- `internal/core/` contains workflow, runtime, run, workspace, and port
  contracts. It has no dependency on CLI, daemon, adapters, filesystem, or
  external processes.
- `internal/app/` coordinates use cases, including goal and workspace flows.
- `internal/adapters/` owns provider, persistence, execution, event,
  extension, YAML, Git/worktree, and local-workspace integrations.
- `internal/agentv2/` is the provider/session protocol. It remains separate
  from `internal/adapters/agent/`, which contains concrete provider adapters.
  Renaming it to `internal/agent/` would add churn without improving the
  boundary while both v1 and v2 APIs are supported.
- `internal/bootstrap/` composes runtime dependencies and is intentionally
  outside `internal/core/`.
- `tests/integration/` contains cross-package integration tests, including
  release packaging checks that execute `scripts/release.sh`.
- `tests/e2e/` is the black-box suite; its data lives in
  `tests/fixtures/e2e/`. Package-internal Go tests remain beside the package
  they test when they need unexported behavior. This is the documented
  exception to the repository-wide test location.
- `tests/helpers/` contains shared test-only utilities, including module-root
  discovery, so test packages do not depend on a fixed relative depth.
- `web/src/test/` contains frontend tests because Vitest and TypeScript use the
  frontend package as their compilation root. They are not duplicated in
  `tests/`; the Go and frontend test runners have different module boundaries.

## Migration completed

The old `test/e2e/` suite and `test/testdata/` fixture were moved to
`tests/e2e/` and `tests/fixtures/`. The release script integration tests moved
from `scripts/` to `tests/integration/`. Harness path resolution now discovers the
module root from `go.mod`, so tests can run from the repository root without
depending on a fixed relative path. CI, Make targets, README examples, and
the testing guide use the new paths.

## Removal audit

The legacy goal fake-response fixture had no references in Go, CI, scripts, or
documentation after the migration and was removed. No package, adapter,
command, flag, or dependency was removed: each remaining candidate has active
consumers or is part of a documented public workflow surface. Generated goal
runs and the versioned `schedule_tools.go.bak` backup were also removed.

## Validation contract

The supported checks are:

```sh
go test ./...
go vet ./internal/... ./cmd/agentflow/... ./cmd/agentflowd/...
go build ./cmd/agentflow
go build ./cmd/agentflowd
go list ./...
make test-integration
make test-e2e
make test-e2e-integration
```

For frontend changes, run `bun run check`, `bun run test`, and `bun run build`
from `web/`.
