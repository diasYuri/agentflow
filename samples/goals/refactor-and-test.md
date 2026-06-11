# Sample goal: refactor and add tests

## How to use

```sh
agentflow goal -f samples/goals/refactor-and-test.md
```

## Goal

Refactor `internal/cli/render.go` to use a small `table`
helper instead of hand-rolled `strings.Repeat` padding. After
the refactor, add a unit test (`render_test.go`) that covers
the three column-alignment cases. Don't change the public
function signatures. Run `go test ./internal/cli/...` to
verify.
