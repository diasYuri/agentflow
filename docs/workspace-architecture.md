# Workspace architecture

Workspace is the canonical isolation boundary for AgentFlow state. Project remains the named repository root inside a workspace and continues to be accepted by legacy commands and routes.

## Dependency direction

The supported dependency flow is:

```text
CLI / Web / Slack / daemon
              |
              v
        internal/bootstrap
              |
              v
      application use cases
              |
              v
        core + ports  <--- adapters
```

`internal/bootstrap` owns construction of concrete workflow providers, repositories, event sinks, shell runners and workspace storage. `internal/core/workspace` contains only identifiers and domain values. `internal/app/workspace` owns CRUD and resolution. `internal/adapters/workspace/local` owns paths and JSON persistence.

The architecture test rejects infrastructure and delivery imports from `internal/core`, rejects adapters and delivery packages from `internal/app`, and prevents CLI, Web and Slack from importing runtime handlers.

## Identity and resolution

- The legacy workspace has the immutable ID `default`.
- New workspaces receive UUIDs.
- New projects receive UUIDs.
- A legacy project without an ID receives a deterministic `legacy-<hash>` ID when read. Its ID is persisted on the next write.
- Workspace names are mutable selectors. Project names are unique only inside their workspace.
- `workspace.Context` carries the workspace ID, optional project ID, project name and a snapshot of the resolved project root.

CLI resolution accepts a workspace ID or name through `--workspace`. Omitting it selects `default`. `--project` accepts a project ID or name inside that workspace.

## Local data layout

Legacy data is not moved:

```text
~/.agentflow/
  projects.json
  runs/
  schedules.json
  agentflowd.sqlite
  web/web-sessions.sqlite
  workspaces.json
  workspaces/<workspace-id>/
    projects.json
    runs/
    workflows/internal/
```

`projects.json` remains the project registry for `default`. New workspace project registries and run directories are namespaced below `workspaces/<workspace-id>`.

The daemon keeps one SQLite database. Run rows, workflow definitions and Web session rows carry `workspace_id` and `project_id` where applicable; legacy definition rows are backfilled idempotently to `default`. Workspace-aware indexes keep the main access paths scoped. Definition names are unique inside a workspace, and their generated JSON mirrors are written below that workspace's `workflows/internal/` directory.

Schedules remain in the compatible global JSON file, but every normalized entry carries its workspace and optional project identity. The dispatcher restores `--workspace` and `--project` when it launches a run.

## Compatibility contract

- Existing commands without `--workspace` operate in `default`.
- `project` and `--project` remain valid.
- `/api/v1/projects` remains the default-workspace compatibility surface.
- `/api/v1/workspaces` and `/api/v1/workspaces/{id}/projects` expose canonical identities.
- Existing `projects.json`, runs, sessions and schedules are read in `default`.
- The external Slack workspace identifier remains `external_workspace_id`; it is not an AgentFlow workspace ID.

## Runtime propagation

The workspace context is persisted in run metadata, checkpoints, summaries, events, daemon requests and daemon run rows. Resume reconstructs it from the checkpoint and stored request. Foreground and daemon execution use the workspace-specific run root for non-default workspaces.

Web sessions snapshot workspace, project and root identity. Legacy session APIs query only `default`; workspace-aware application calls use `ListInWorkspace`.

## Rules for future modules

Future memory, knowledge, wiki or skill modules must:

1. require `workspace.Context` at their application boundary;
2. key persisted records and indexes by `workspace_id`;
3. expose ports from the domain or application layer;
4. keep filesystem, SQLite and transport code in adapters;
5. preserve the `default` compatibility namespace unless a versioned breaking change is introduced.

No placeholder interfaces are reserved for those modules.
