# Repository Guidelines

## Layout

- `cmd/agentflow/` (CLI) and `cmd/agentflowd/` (background daemon) are the two binaries. `agentflow run` uses the daemon by default; `-it` runs in the foreground.
- `internal/cli/` parses flags and dispatches commands (cobra).
- `internal/app/` coordinates use cases; depends only on `internal/core` and `internal/ports`. `internal/app/goal/` is the goal-driven orchestrator: refines a free-form goal, generates a workflow spec, validates it, and hands it off to the regular runtime.
- `internal/core/{workflow,runtime,run,ports}/` is the DSL model, planner, executor, and ports — must stay independent of `cli`, `daemon`, `adapters`, and any filesystem or process execution. `core.RunSource` discriminates file-loaded (`workflow`) from goal-generated (`goal`) runs; goal runs persist under `<runRoot>/dynamic/<id>/`.
- `internal/agentv2/` is the v2 streaming / session-aware provider interface. All agents (codex, claude, pi, opencode, fake) implement both v1 (`ports.AgentProvider.Run`) and v2 (`agentv2.Provider.RunV2`).
- `internal/adapters/{yaml,agent,shell,worktree,events,extension,runrepo}/` wire the core to YAML, providers, Git, SQLite, Bun RPC, etc.
- `internal/daemon/` persists runs (SQLite at `~/.agentflow/agentflowd.sqlite`) and exposes the Unix socket RPC.
- `internal/tui/`, `internal/web/`, `internal/slack/`, `internal/agentchannel/`, `internal/workflowctl/`, `internal/runtime/` (schedule dispatch), and `internal/version/` are leaf surfaces.
- `samples/workflows/` + `samples/inputs/` are the canonical fixtures for samples and tests. `samples/goals/` contains sample goal inputs for `agentflow goal`.
- `tests/e2e/` is the E2E suite and `tests/fixtures/` owns its static inputs. Package-internal Go tests intentionally remain beside production packages; see `docs/testing-architecture.md`.
- `web/` is a Vite + React frontend (bun-managed, biome for lint/format).
- `Formula/agentflow.rb` is the Homebrew tap entry.
- Local-only paths (not committed content, but generated during use): `.agentflow/runs/`, `.agentflow/runs/dynamic/` (goal runs), `.agentflow/{plans,specs}/`, `.pi-lens/`, `.playwright-mcp/`, `.tmp/`. `.agentflow/workflows/` is repository-owned when used for project workflow definitions.

## Build, Test, Lint

- `go test ./...` is the developer baseline. CI runs `go test -race -shuffle=on ./internal/... ./cmd/agentflow/... ./cmd/agentflowd/...`.
- `go vet ./internal/... ./cmd/agentflow/... ./cmd/agentflowd/...` is required.
- `go build ./cmd/agentflow` and `go build ./cmd/agentflowd` build both binaries.
- `go mod tidy && git diff --exit-code go.mod go.sum` is enforced in CI — keep the module file clean.
- E2E: `go test -tags=e2e -v -count=1 -timeout=10m ./tests/e2e/...` (fast subset: CLI + graph + dry-run + harness + runtime). Add `integration` for the slower daemon cases: `go test -tags="e2e integration" ...`.
- E2E tests call `h.Build()` on the `tests/e2e.Harness` before any `Run`/`RunDaemon`. They build into a shared package-level temp dir, so don't expect per-test binaries.
- Make target: `make test` is a thin wrapper around `go test ./...`.

## Gotchas

- `github.com/diasYuri/go-codex-sdk` is required but not replaced in `go.mod`. CI checks it out as a sibling repo and runs `go mod edit -replace github.com/diasYuri/go-codex-sdk=${{ github.workspace }}/../go-codex-sdk` before any Go step. Release pins the SDK to a specific commit. Local builds usually need the same replace directive if you touch provider code.
- `tests/e2e/harness.go` overrides `HOME` and `AGENTFLOW_HOME` for every test. On macOS, the harness uses `/tmp` because Darwin's `t.TempDir()` path exceeds the 104-byte Unix-socket limit. Don't refactor that branch without testing on Linux too.
- `codex`, `claude`, or `pi` must be on `PATH` to run `kind: agent` workflows. `kind: extension` needs `bun` and `agentflow-extension-rpc` (`npm install -g @agentflow/extensions`).
- Runtime state lives at `~/.agentflow/`: `agentflowd.sock`, `agentflowd.pid`, `agentflowd.log`, `agentflowd.sqlite`, `runs/`, `projects.json`, `schedules.json`. In-repo runs default to `.agentflow/runs/`.
- `agentflow doctor` validates the local environment (provider binaries, bun, paths).
- `scripts/release.sh <version> <os> <arch> [outdir]` is the release packager — sets `main.buildVersion/Commit/Date` via `-ldflags`. Do not edit the `init()` block in `cmd/agentflow/main.go` that maps these into `internal/version`.

## Coding Conventions

- Go 1.26.1, `gofmt` on every change. `go vet` and `go test -race` must pass.
- Keep `.go` files under ~300 lines; split by responsibility when they grow.
- No comments unless explicitly asked (project default).
- Preserve the `core` ↔ `adapters` boundary: do not import `cli`, `daemon`, filesystem, or `os/exec` from `internal/core/...`. Use ports + adapters.
- Prefer table-driven tests in `internal/core/...` and `internal/app/...`. Put realistic YAML/JSON in `samples/`.
- For provider-swappable behavior, follow the `ports.AgentProvider` pattern (see `internal/adapters/agent/fake/` for an in-memory test provider — preferred for agent-node regression tests).

## Workflow

- Default branch is `main`; CI runs on push and PR to `main`.
- Short imperative commit subjects (e.g. `add workflow validation test`). No release/commit convention is enforced.
- PRs: one change set, summary of behavior changes, test results, and any `samples/` updates. Attach terminal output only when CLI output or generated artifacts change.
- Do not commit unless explicitly asked.
