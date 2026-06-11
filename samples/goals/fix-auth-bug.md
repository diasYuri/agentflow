# Sample goal: fix an auth bug

This is a sample input for `agentflow goal`. The orchestrator
refines the goal through a multi-turn conversation, generates
a workflow, validates it, and (in non-dry-run mode) launches
the run.

## How to use

```sh
# Dry-run: generate + validate the spec, do not launch.
agentflow goal -f samples/goals/fix-auth-bug.md --dry-run

# Interactive REPL: refine the goal with the orchestrator.
agentflow goal -f samples/goals/fix-auth-bug.md

# Non-interactive: single round-trip, no user input.
agentflow goal -f samples/goals/fix-auth-bug.md --non-interactive --yes
```

## Goal

The auth flow in `cmd/server` rejects valid JWTs when the
issuer is behind a regional CDN, but only in production. Repro
locally, then fix the JWT validation logic so the issuer URL
comparison is case-insensitive and tolerates trailing slashes.
Add a unit test that covers the regression. The fix should be
in `internal/auth/jwt.go`; tests in `internal/auth/jwt_test.go`.
