# Workspace implementation inventory

## Documentation and modules

- `README.md`: documents workspace commands, flag and module boundaries.
- `docs/cli.md`: documents CLI workspace resolution.
- `docs/web.md`: documents workspace HTTP routes.
- `docs/workspace-architecture.md`: records the architecture, storage layout and compatibility decision.
- `docs/workspace-implementation-inventory.md`: records this change inventory and remaining risks.
- `go.sum`: adds checksums required by `go mod tidy`.
- `internal/core/workspace/model.go`, `model_test.go`: canonical IDs, entities, context, validation and domain tests.
- `internal/app/workspace/service.go`, `service_test.go`: workspace/project CRUD, scoped resolution and isolation tests.
- `internal/adapters/workspace/local/store.go`, `store_test.go`: JSON persistence, legacy loading, deterministic legacy IDs and namespaced paths.
- `internal/bootstrap/runtime.go`, `runtime_test.go`: runtime composition moved out of `internal/app`.
- `internal/bootstrap/workspace.go`: workspace composition entry point.
- `internal/app/runtime.go`, `runtime_test.go`: removed after the move to bootstrap.
- `internal/architecture/dependencies_test.go`: static dependency-direction gate.

## Runtime and goal context

- `internal/core/run/types.go`: persists workspace context in events, metadata, summaries and checkpoints.
- `internal/core/workflow/inputs.go`: moves deterministic input resolution into the workflow domain.
- `internal/core/runtime/run_workflow.go`: propagates context into execution and resume.
- `internal/core/runtime/run_workflow_test.go`: makes fan-out completion ordering deterministic under race.
- `internal/core/runtime/handlers/helpers.go`: adds workspace request/options and delegates input resolution.
- `internal/core/runtime/handlers/state.go`: stores and exposes workspace identity to expressions.
- `internal/core/runtime/handlers/execution.go`: creates workspace-aware run metadata.
- `internal/core/runtime/handlers/execution_lifecycle.go`: restores context on resume.
- `internal/core/runtime/handlers/execution_finalization.go`: persists context in checkpoints, summaries and events.
- `internal/core/runtime/handlers/execution_fanout.go`: records the first completed fan-out failure without a scheduling race.
- `internal/core/runtime/handlers/execution_execute_branches_test.go`: removes the invalid `unsafe.Pointer` test.
- `internal/app/goal/types.go`, `launcher.go`: carries workspace context through goal runs and runtime options.
- `internal/agentchannel/chatagent/tools.go`: removes the reverse dependency on runtime handlers.

## Daemon persistence and lifecycle

- `internal/daemon/api.go`: adds workspace/project identity to run and heal DTOs.
- `internal/daemon/manager.go`: defaults legacy requests and namespaces non-default run roots.
- `internal/daemon/manager_lifecycle_recovery.go`: uses bootstrap composition during recovery.
- `internal/daemon/daemon.go`, `heal_supervisor.go`: use bootstrap composition and preserve heal workspace identity.
- `internal/daemon/store.go`, `store_runs.go`: migrate, index, read and write workspace-scoped run columns.
- `internal/daemon/store_additional_test.go`: updates scripted SQLite fixtures for source and workspace columns.
- `internal/daemon/workspace_test.go`: verifies run paths, backfill and workspace indexes.
- `internal/adapters/agent/pi/provider_process_additional_test.go`: removes the timing-sensitive two-second process deadline.

## CLI and schedules

- `internal/cli/root.go`, `root_commands.go`, `root_commands_flags.go`: add the global `--workspace` option and command registration.
- `internal/cli/root_commands_workspace.go`: implements `workspace add|list|remove`.
- `internal/cli/root_commands_project.go`: resolves project CRUD inside the selected workspace.
- `internal/cli/root_runtime.go`: bridges CLI project behavior to the canonical service and enforces explicit run scope.
- `internal/cli/root_commands_run.go`, `root_commands_workflow_run.go`: pass context to foreground/daemon runs and scope run listings.
- `internal/cli/root_commands_workflow.go`, `root_commands_workflow_actions.go`: propagate workspace selection to run controls.
- `internal/cli/root_commands_validate.go`, `workflow_definitions.go`: resolve project/workflow references inside the selected workspace.
- `internal/cli/root_commands_goal.go`: namespaces goal runs and heal jobs.
- `internal/cli/schedule.go`: stores, lists and removes schedules by workspace.
- `internal/app/schedules.go`: adds schedule workspace/project identity and legacy defaults.
- `internal/workflowctl/schedules/spec.go`: preserves workspace flags when dispatching.
- `internal/workflowctl/refs/resolver.go`, `resolver_test.go`: removes the application-registry dependency and uses canonical project values.
- `internal/cli/root_uncovered_branches_additional_test.go`: removes a nondeterministic external-delete race test.
- `tests/e2e/daemon_test.go`: updates the run-list assertion to the canonical `workflow runs` command.

## Web sessions and API

- `internal/agentchannel/persistence/types.go`, `schema.go`, `db.go`, `sessions_repo.go`: add session workspace columns, backfill, indexes and scoped queries.
- `internal/agentchannel/session/service.go`: resolves canonical workspace/project context with a default-workspace compatibility fallback.
- `internal/web/command.go`: constructs the workspace service through bootstrap.
- `internal/web/api/api.go`, `projects.go`, `sessions.go`, `workspaces.go`: add canonical routes, additive IDs, scoped session creation/listing and access checks.
- `internal/web/api/api_helpers_test.go`, `api_test.go`: configure the service and verify workspace/project/session isolation.
- `web/src/types/index.ts`: adds workspace and additive identity fields.
- `web/src/lib/api.ts`, `store.ts`, `query-utils.ts`: add workspace-aware calls, persisted selection and cache scoping.
- `web/src/components/project-rail.tsx`, `session-rail.tsx`: add the selector and scoped project/session navigation.
- `web/src/features/project/project-view.tsx`, `dashboard/dashboard-view.tsx`, `workflow/workflow-view.tsx`: scope project, run and workflow caches and requests.
- `web/src/features/conversation/composer.tsx`, `session/session-view.tsx`, `settings/settings-view.tsx`: formatting required by the Web quality gate.
- `internal/web/assets/static/shell.js`: rebuilt production Web bundle.

## Remaining risks and intentional limits

- Workflow-definition rows are scoped in the daemon SQLite store. The definition service, HTTP API and daemon client accept a workspace context, definition names are unique per workspace, and cross-workspace lookup returns not found.
- The daemon uses one SQLite file and stores workspace columns, but callers that omit an explicit workspace retain legacy ID-based run-control behavior. Explicit `--workspace` controls are checked.
- Runtime handlers still contain filesystem/environment operations. Moving secret, artifact, extension and working-directory behavior behind ports remains a separate refactor because it changes the executor service contract.
- Goal specs and heal markers still use their existing filesystem implementation; they now use workspace-specific roots and identities, but have not yet moved behind repositories.
- Chat tools no longer import runtime handlers, but their workflow-control DTO interface still references daemon DTOs.
- Schedules remain in the compatible global `schedules.json`; entries and CLI views are workspace-scoped, and dispatch restores workspace/project flags.
