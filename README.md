# AgentFlow

```text
     ___                    __  ______
    /   | ____ ____  ____  / /_/ ____/___ _      __
   / /| |/ __ `/ _ \/ __ \/ __/ /_  / __ \ | /| / /
  / ___ / /_/ /  __/ / / / /_/ __/ / /_/ / |/ |/ /
 /_/  |_\__, /\___/_/ /_/\__/_/    \____/|__/|__/
       /____/

      YAML workflows for local coding agents
```

AgentFlow turns development processes into versioned, auditable, reproducible YAML workflows. You describe the sequence. The engine executes it with explicit dependencies, controlled parallelism, human approval, persisted artifacts, and local agent support through the CLI.

It is designed to be one of the most complete platforms for local agent workflows: predictable like classic automation, flexible like a modern orchestrator, and concrete enough for real-world repository work.

## Why Use It

- Repeatable: the same workflow follows the same sequence every time.
- Auditable: `graph` and `dry-run` show the plan before execution.
- Composable: mix `agent`, `bash`, `transform`, `map`, `approval`, and `noop` in the same graph.
- Parallel where it matters: expand lists with `for_each`, `concurrency`, and `max_items`.
- Persistent: runs, logs, events, and artifacts are stored locally.
- Local by default: it runs in your environment, on your repository, with your binaries.

## What It Does

- Defines workflows in YAML with `inputs`, `vars`, `secrets`, `defaults`, `execution`, and `nodes`.
- Runs local agents with `provider: codex`, `provider: claude`, `provider: pi`, or `provider: opencode`.
- Orchestrates local commands with `kind: bash` and data transformations with `kind: transform`.
- Fans out work with `kind: map` and joins branches with `kind: noop`.
- Supports human approval, pause-on-failure, and run resume.
- Controls workflows and runs through the CLI, local daemon, TUI, and web conversation studio.

## Requirements

- Go 1.26.1+ (only for development builds)
- `codex`, `claude`, `pi`, or `opencode` on `PATH` when a workflow uses `kind: agent`
- `bun` on `PATH` when a workflow uses `kind: extension`

## Extensions

AgentFlow extension nodes run JavaScript/TypeScript through the Bun RPC adapter.
Install the adapter binary so `agentflow-extension-rpc` is available in `PATH`:

```bash
npm install -g @agentflow/extensions
```

Inside each extension project, add the SDK:

```bash
bun add @agentflow/extensions
```

See [docs/extension-nodes.md](docs/extension-nodes.md) for the workflow
contract, directory layout, and node examples.

## Installation

The quickest way to get AgentFlow is through Homebrew or a direct download from GitHub Releases. See [docs/installation.md](docs/installation.md) for detailed steps, checksum verification, shell completions, and upgrade guidance.

```bash
brew tap diasYuri/agentflow https://github.com/diasYuri/agentflow
brew install agentflow
```

After installing, run `agentflow doctor` to validate your environment.

## CLI

### Main Commands

- `agentflow validate <workflow>`: validate a workflow.
- `agentflow graph <workflow>`: print the Mermaid graph.
- `agentflow dry-run <workflow>`: resolve inputs and show the plan.
- `agentflow run <workflow>`: execute through `agentflowd` by default.
- `agentflow run <workflow> -it`: run in the foreground without the daemon.
- `agentflow goal "<free-form goal>"`: refine a goal through a multi-turn conversation with an orchestrator agent (pi v2 by default), generate a workflow, and launch it. The generated spec and run live under `~/.agentflow/runs/dynamic/<id>/` for resilience. See [Goal-driven orchestration](#goal-driven-orchestration) below.
- `agentflow migrate <workflow>`: migrate workflow v1 to v2.
- `agentflow project add <name> <path>`: register a project.
- `agentflow project list`: list registered projects.
- `agentflow project remove <name>`: remove a project.
- `agentflow workspace add <name>`: create an isolated workspace.
- `agentflow workspace list`: list workspaces and their stable IDs.
- `agentflow workspace remove <id-or-name>`: remove an empty non-default workspace.
- `agentflow daemon start|stop|status`: control the local daemon.
- `agentflow tui`: open the interactive terminal UI.
- `agentflow web`: start the local AgentFlow web server (see [docs/web.md](docs/web.md)).

### `workflow` Namespace

- `agentflow workflow run <workflow>`: start a run in the daemon.
- `agentflow workflow list`: list local workflow definitions.
- `agentflow workflow definitions <workflow>`: inspect a workflow definition, including inputs, outputs, and graph.
- `agentflow workflow runs`: list known runs.
- `agentflow workflow status <id>`: show a run status.
- `agentflow workflow watch <id>`: follow a run until it finishes.
- `agentflow workflow logs <id>`: print run events.
- `agentflow workflow artifacts <run_id>`: list artifacts.
- `agentflow workflow artifact show <run_id> <artifact_id>`: show an artifact.
- `agentflow workflow artifact path <run_id> <artifact_id>`: print the local artifact path.
- `agentflow workflow cancel <id>`: cancel a run.
- `agentflow workflow pause <id>`: request a graceful pause.
- `agentflow workflow resume <id>`: resume a paused run.
- `agentflow workflow approve <id>`: approve a run waiting for human decision.
- `agentflow workflow reject <id>`: reject a run waiting for human decision.
- `agentflow workflow summary <run_id>`: show a run summary.
- `agentflow workflow timeline <run_id>`: show the run timeline.
- `agentflow workflow inspect <run_id>`: show run diagnostics.
- `agentflow workflow schedule add <workflow>`: create a schedule.
- `agentflow workflow schedule list`: list schedules.
- `agentflow workflow schedule remove <id>`: remove a schedule.

## Architecture

AgentFlow is organized to separate intent, planning, and execution. That reduces coupling, makes maintenance easier, and keeps system behavior more predictable.

The workspace isolation model and compatibility contract are documented in [docs/workspace-architecture.md](docs/workspace-architecture.md).

- `cmd/agentflow/` and `cmd/agentflowd/` contain the application entrypoints.
- `internal/cli/` turns commands and flags into explicit actions.
- `internal/app/` coordinates use cases without depending on infrastructure details. `internal/app/goal/` is the goal-driven orchestrator that turns a free-form goal into a workflow.
- `internal/bootstrap/` is the composition root for concrete adapters and runtime services.
- `internal/core/workspace/` models stable workspace/project identity and execution context.
- `internal/core/workflow/` models and validates the workflow DSL.
- `internal/core/runtime/` executes the plan, tracks state, and handles failures.
- `internal/daemon/` persists runs, exposes RPC, and keeps execution running in the background.
- `internal/adapters/` connects the core to YAML, agents, Git, worktrees, SQLite, and other integrations.
- `internal/agentv2/` is the streaming, session-aware v2 provider interface (pi, claude, codex, opencode all implement it).
- `internal/tui/` provides the interactive interface without mixing UI concerns into domain logic.

That separation is what puts AgentFlow ahead of simpler tools: a workflow is not just a prompt script. It becomes an execution artifact with validation, persistence, observability, and state recovery.

In practice, that means:

- you can inspect the graph before running anything;
- you can isolate execution in the background through the daemon;
- you can audit results and artifacts after the run;
- you can repeat the same process across teams without re-explaining the mechanics;
- you can combine deterministic steps and agent-driven steps in one flow;
- you can describe what you want in plain language and let `agentflow goal` design the workflow.

## Goal-driven orchestration

In addition to declared YAML workflows, AgentFlow can **generate a workflow at runtime** from a free-form goal. The orchestrator agent (pi v2 by default) refines the goal through a multi-turn conversation, generates a `WorkflowSpec` JSON document constrained by a JSON schema, validates the spec, and hands it off to the regular runtime.

```sh
# Refine a goal through a REPL and launch the generated workflow.
agentflow goal "fix the auth bug in cmd/server --skip-payment for now"

# Same, with a multi-line goal from disk.
agentflow goal -f samples/goals/fix-auth-bug.md

# Non-interactive: single round-trip, no user input. Good for CI.
agentflow goal "summarize the README" --non-interactive --yes

# Dry-run: generate + validate the spec, do not launch.
agentflow goal "build a tiny test" --dry-run

# Pick a different orchestrator provider. Any v2 provider works.
agentflow goal "summarize the README" --orchestrator claude
```

What happens behind the scenes:

1. **Refine.** The orchestrator (pi v2 by default) reads the goal and asks clarifying questions one at a time until it is unambiguous. The CLI's REPL presents the orchestrator's response and reads the user's reply. The orchestrator outputs a `<refined>` block with a structured summary.
2. **Generate.** The orchestrator receives the refined summary and is asked to emit a `WorkflowSpec` JSON document constrained by a JSON schema. Up to 3 retries on validation failure.
3. **Validate.** The generated spec is validated against the existing workflow validator and plan builder (no cycles, valid node kinds, known providers, etc.).
4. **Persist.** The spec is written to `~/.agentflow/runs/dynamic/<runID>/workflow.yaml`. The run metadata is also written to the daemon's SQLite index with `source=goal`.
5. **Launch.** The run is handed off to the regular `RunWorkflowUseCase`. Events, checkpoints, supervisor, and circuit-breaker all work as for any other run.

Goal runs are first-class runs: they show up in `agentflow workflow list` (filterable by `--source goal`), support `pause` / `resume` / `inspect` / `logs`, and can be re-launched via the persisted spec.

## Useful Flags

- `--input key=value`: add or override an input.
- `--input-json <file>`: load inputs from JSON.
- `--var key=value`: override workflow variables.
- `--max-concurrency <n>`: override `execution.max_concurrency`.
- `--working-dir <path>`: set the base execution directory.
- `--project <name>`: resolve the workflow inside a registered project.
- `--workspace <id-or-name>`: select the workspace; omitted values use the compatible `default` workspace.
- `--codex-path <path>`, `--claude-path <path>`, `--pi-path <path>`: point to the provider binary.
- `--log-format text|json`: control log format.
- `--events-jsonl <path>`: write events as JSONL.
- `--dry-run`: validate and plan without executing.
- `--tag <name>`: set a friendly run or schedule name.
- `--output text|json`: control the output format of query commands.
- `--no-color`: disable colors.
- `--watch`: follow the run until completion.

## Agent Workflows

Workflows with `kind: agent` can use `provider: codex`, `provider: claude`, or `provider: pi`. When `provider` is omitted, the default is `codex`.

The examples below use `go run ./cmd/agentflow` for development inside the repository. If you installed AgentFlow from a release or via Homebrew, replace `go run ./cmd/agentflow` with `agentflow`.

Example with Codex:

```bash
go run ./cmd/agentflow run samples/workflows/fix-github-issue.yaml \
  --input-json samples/inputs/fix-issue.json \
  --codex-path "$(which codex)" \
  -it
```

Example with Claude Code:

```bash
go run ./cmd/agentflow run samples/workflows/claude-code-review.yaml \
  --claude-path "$(which claude)" \
  -it
```

Example with Pi RPC:

```bash
go run ./cmd/agentflow run samples/workflows/pi-code-review.yaml \
  --pi-path "$(which pi)" \
  -it
```

To resolve workflows by name inside a registered project:

```bash
mkdir -p .agentflow/workflows
cp samples/workflows/fix-github-issue.yaml .agentflow/workflows/fix-github-issue.yaml

go run ./cmd/agentflow project add demo .
go run ./cmd/agentflow run fix-github-issue \
  --project demo \
  --input-json samples/inputs/fix-issue.json \
  --codex-path "$(which codex)"
```

## DSL

A workflow declares `version`, `name`, `inputs`, `vars`, `secrets`, `defaults`, `execution`, and a list of `nodes`.

Supported node types:

- `agent`: delegate work to an agent.
- `approval`: pause for human decision.
- `bash`: run local commands and capture output.
- `extension`: run JavaScript/TypeScript extensions through the Bun RPC adapter.
- `transform`: transform data between stages.
- `map`: expand a list into parallel executions.
- `noop`: create milestones, joins, and conditional stages without external side effects.

Common DSL features:

- `depends_on` for explicit dependencies.
- `when` for conditional execution.
- `go_to_if` for controlled loops.
- `for_each`, `concurrency`, and `max_items` for fan-out.
- `output_schema` for structured agent responses.
- `secrets` for reading sensitive values from the environment.
- `artifacts` for persisting relevant workflow outputs.
- `execution.pause_when_fail` to pause failed runs and resume later.

## Daemon And Local State

By default, `agentflow run <workflow>` uses the local `agentflowd` daemon. The daemon stores runs and metadata at:

- Socket: `~/.agentflow/agentflowd.sock`
- PID: `~/.agentflow/agentflowd.pid`
- Log: `~/.agentflow/agentflowd.log`
- Database: `~/.agentflow/agentflowd.sqlite`
- Runs: `~/.agentflow/runs`
- Projects: `~/.agentflow/projects.json`
- Schedules: `~/.agentflow/schedules.json`

Example:

```bash
agentflow daemon start
agentflow workflow run review-changed-files --input-json samples/inputs/review-files.json
agentflow workflow runs
agentflow workflow logs <run_id>
```

### Knowledge embeddings

Knowledge works without embeddings by default: lexical retrieval and local knowledge storage remain enabled, while semantic vector search is disabled. Set `AGENTFLOW_EMBEDDINGS_PROVIDER=disabled` to choose that mode explicitly.

To enable semantic search, configure both a supported provider and its optional connection settings outside workflow YAML:

```bash
export AGENTFLOW_EMBEDDINGS_PROVIDER=ollama
export AGENTFLOW_EMBEDDINGS_MODEL=nomic-embed-text
export AGENTFLOW_EMBEDDINGS_BASE_URL=http://127.0.0.1:11434
```

`openai` and `openai-compatible` are also supported. Choose the key variable name with `AGENTFLOW_EMBEDDINGS_API_KEY_ENV` (it defaults to `OPENAI_API_KEY`) and set the key in that environment variable. Never put embedding keys, provider keys, or user secrets in YAML or logs. Use `agentflow doctor` to check the daemon binary and local daemon status; if startup fails, inspect `~/.agentflow/agentflowd.log`.

## V2 support

- **DSL V2:** imports, steps, hooks, outputs, schemas, and migration run in both foreground and daemon modes. See [the DSL reference](docs/workflow-dsl-v2.md).
- **agentv2:** normal `kind: agent` nodes prefer the streaming/session protocol when their configured provider implements it, emitting `session.*` and `turn.*` events. Providers that only implement V1 keep working through the V1 fallback.
- **Session resume:** checkpoints retain only the provider, session identifier, and resume token. Codex, Claude, OpenCode, and the deterministic fake provider can safely resume; Pi starts a fresh session after a paused or restarted run and emits `session.resume_skipped` with the reason. Prompts, environment values, and provider metadata are never retained in checkpoints.
- **API/channel V2:** objectives, plans, and external identity mappings are scoped to workspace/project and exposed by the daemon and web APIs.

The deterministic verification baseline is `go test ./...`, `go test -race ./...`, `go vet ./...`, builds of both binaries, and `go test -tags=e2e -v -count=1 -timeout=10m ./tests/e2e/...`. The manual validation scripts are [v2/gaps/90-manual-dsl-v2.md](v2/gaps/90-manual-dsl-v2.md), [91-manual-agentv2-and-goal.md](v2/gaps/91-manual-agentv2-and-goal.md), and [92-manual-channel-v2.md](v2/gaps/92-manual-channel-v2.md).

## Included Examples

The examples in `samples/workflows/` and `samples/inputs/` cover real cases such as:

- changed-file reviews
- failure repair
- release notes
- security review
- workflow migration
- schedules
- validation loops
- human approval

See also [samples/README.md](samples/README.md) for ready-to-run commands and descriptions of the samples.

## Security

Workflows can run local commands. Review each `command` before running it. Use `graph` and `dry-run` to audit the plan, and prefer `-it` when you want to keep execution in the foreground.

## Testing

Run the unit-test suite:

```bash
go test ./...
```

Run the fast end-to-end subset (CLI validation, graph, dry-run, harness, and runtime):

```bash
go test -tags=e2e ./tests/e2e/...
```

Run the full E2E suite including slower daemon integration cases:

```bash
go test -tags="e2e integration" ./tests/e2e/...
```

The E2E suite builds `agentflow` and `agentflowd` once per package, executes them in isolated temp directories, and cleans up automatically.

## Next Steps

1. Install AgentFlow via [docs/installation.md](docs/installation.md) or run directly from source:
   `go run ./cmd/agentflow validate samples/workflows/fix-github-issue.yaml`.
2. Execute `agentflow dry-run ...` (or `go run ./cmd/agentflow dry-run ...` from source)
   against a real workflow in your repository.
3. Copy a sample into `.agentflow/workflows/` and adapt it to your process.
