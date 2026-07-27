# Test architecture

`tests/` is the repository-owned location for cross-package test suites and their data:

- `tests/e2e/` runs the built CLI and daemon as black boxes.
- `tests/integration/` contains cross-package tests that exercise real scripts,
  subprocesses, filesystem behavior, or adapters through public seams.
- `tests/fixtures/` contains static E2E fixture data.
- `tests/helpers/` contains shared test-only utilities such as module-root
  discovery.

Go package tests that exercise unexported behavior remain beside the production package under `internal/`, `cmd/`, or `scripts/`. This is intentional: moving a `package workflow` test, for example, to `tests/unit` would make it a different Go package and would require exporting implementation-only APIs. That would weaken the domain boundary and turn test-only details into public contracts.

Those co-located tests are the unit and adapter-integration suites and continue to run from the repository root with `go test ./...`. New black-box tests belong under `tests/`; new package-internal tests belong next to the package they verify. Do not duplicate either class of test.

The shared helper package is intentionally limited to repository-test
utilities. Directories are added only when they acquire real contents.

## Commands

```sh
make test-unit
make test-integration
make test-e2e
make test-e2e-integration
```

CI runs the unit suite with race detection, the integration suite, and the two
E2E modes separately.
