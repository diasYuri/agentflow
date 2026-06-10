package handlers

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"golang.org/x/sync/semaphore"

	coreports "github.com/diasYuri/agentflow/internal/core/ports"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

func TestShouldCoverHelperEdgeBranches(t *testing.T) {
	t.Run("loads_optional_secret_without_env_name", func(t *testing.T) {
		secrets, err := loadSecrets(coreworkflow.WorkflowSpec{
			Secrets: map[string]coreworkflow.SecretSpec{
				"optional": {Required: false},
			},
		})
		if err != nil {
			t.Fatalf("loadSecrets failed: %v", err)
		}
		if len(secrets) != 0 {
			t.Fatalf("expected optional secret without env to be ignored, got %#v", secrets)
		}
	})

	t.Run("uses_node_working_dir_and_absolute_paths", func(t *testing.T) {
		if got := effectiveWorkingDir(coreworkflow.WorkflowSpec{}, coreworkflow.NodeSpec{WorkingDir: "node-work"}); got != "node-work" {
			t.Fatalf("expected node working dir, got %q", got)
		}
		if got := resolvePath("", "relative"); got != "relative" {
			t.Fatalf("expected relative path to be cleaned without base, got %q", got)
		}
		abs := filepath.Join(t.TempDir(), "absolute")
		if got := resolvePath("/base", abs); got != filepath.Clean(abs) {
			t.Fatalf("expected absolute path to remain absolute, got %q", got)
		}
	})

	t.Run("returns_empty_first_failure_and_fallback_names_when_inputs_do_not_match", func(t *testing.T) {
		if got := firstFailureReason(map[string]corerun.NodeResult{"ok": {Status: corerun.NodeSuccess}}); got != "" {
			t.Fatalf("expected empty failure reason, got %q", got)
		}
		if got := sanitizeName("!!!"); got != "workflow" {
			t.Fatalf("expected fallback workflow name, got %q", got)
		}
		if got := exprSafeKey("!!!"); got != "artifact" {
			t.Fatalf("expected fallback artifact key, got %q", got)
		}
	})

	t.Run("materializes_declared_outputs_and_reports_validation_failures", func(t *testing.T) {
		if got, err := materializeDeclaredOutputs(coreworkflow.NodeSpec{ID: "node"}, "raw"); err != nil || got != nil {
			t.Fatalf("expected empty outputs to pass through, got %#v %v", got, err)
		}

		scalarNode := coreworkflow.NodeSpec{
			ID: "scalar",
			Outputs: map[string]coreworkflow.NodeOutputSpec{
				"value": {Type: "string"},
			},
		}
		if got, err := materializeDeclaredOutputs(scalarNode, "hello"); err != nil || got["value"] != "hello" {
			t.Fatalf("expected scalar output to materialize, got %#v %v", got, err)
		}
		if _, err := materializeDeclaredOutputs(scalarNode, map[string]any{}); err == nil || !strings.Contains(err.Error(), "value is required") {
			t.Fatalf("expected missing value error, got %v", err)
		}
		if _, err := materializeDeclaredOutputs(coreworkflow.NodeSpec{
			ID: "typed",
			Outputs: map[string]coreworkflow.NodeOutputSpec{
				"value": {Type: "integer"},
			},
		}, "hello"); err == nil || !strings.Contains(err.Error(), "outputs.value") {
			t.Fatalf("expected validation error, got %v", err)
		}
		if _, err := materializeDeclaredOutputs(coreworkflow.NodeSpec{
			ID: "schema",
			Outputs: map[string]coreworkflow.NodeOutputSpec{
				"value": {Schema: map[string]any{"type": "object", "required": []any{"missing"}}},
			},
		}, map[string]any{"value": map[string]any{"present": true}}); err == nil || !strings.Contains(err.Error(), "outputs.value") {
			t.Fatalf("expected schema validation error, got %v", err)
		}

		multiNode := coreworkflow.NodeSpec{
			ID: "multi",
			Outputs: map[string]coreworkflow.NodeOutputSpec{
				"first":  {Type: "string"},
				"second": {Type: "string"},
			},
		}
		if _, err := materializeDeclaredOutputs(multiNode, "raw"); err == nil || !strings.Contains(err.Error(), "expected object result") {
			t.Fatalf("expected object result error, got %v", err)
		}
		if got, err := materializeDeclaredOutputs(multiNode, map[string]any{"first": "one", "second": "two"}); err != nil || !reflect.DeepEqual(got, map[string]any{"first": "one", "second": "two"}) {
			t.Fatalf("expected multi-output materialization, got %#v %v", got, err)
		}
	})

	t.Run("converts_string_keyed_values_and_rejects_unsupported_inputs", func(t *testing.T) {
		if got, ok := toStringKeyMap(map[string]string{"a": "b"}); !ok || got["a"] != "b" {
			t.Fatalf("expected string map conversion, got %#v %v", got, ok)
		}
		if got, ok := toStringKeyMap(map[string]int{"a": 1}); !ok || got["a"] != 1 {
			t.Fatalf("expected reflect map conversion, got %#v %v", got, ok)
		}
		type sample struct {
			Name   string
			hidden string
		}
		if got, ok := toStringKeyMap(sample{Name: "value", hidden: "ignore"}); !ok || got["Name"] != "value" {
			t.Fatalf("expected struct conversion, got %#v %v", got, ok)
		}
		if _, ok := toStringKeyMap(42); ok {
			t.Fatal("expected unsupported input to fail")
		}
		if _, ok := toStringKeyMap(nil); ok {
			t.Fatal("expected nil input to fail")
		}
	})

	t.Run("evaluates_for_each_items_and_supports_nested_template_values", func(t *testing.T) {
		state := newExecutionState(
			"helpers-1",
			coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "helpers-flow"}},
			map[string]any{"items": []any{"a", "b"}, "name": "agentflow"},
			map[string]any{},
			corerun.NewSecretMasker(map[string]any{}),
			time.Now(),
		)
		executor := &Executor{}

		items, err := executor.forEachItems(context.Background(), state, coreworkflow.NodeSpec{})
		if err != nil || !reflect.DeepEqual(items, []any{nil}) {
			t.Fatalf("expected default for_each item, got %#v %v", items, err)
		}

		items, err = executor.forEachItems(context.Background(), state, coreworkflow.NodeSpec{ForEach: "${inputs.items}"})
		if err != nil || !reflect.DeepEqual(items, []any{"a", "b"}) {
			t.Fatalf("expected evaluated for_each items, got %#v %v", items, err)
		}

		if _, err := executor.forEachItems(context.Background(), state, coreworkflow.NodeSpec{ForEach: "${1+}"}); err == nil {
			t.Fatal("expected template evaluation error")
		}
	})

	t.Run("renders_environment_values_and_reports_errors", func(t *testing.T) {
		ctx := coreworkflow.EvalContext{Inputs: map[string]any{"name": "agentflow"}}
		if got, err := renderEnv(nil, ctx); err != nil || got != nil {
			t.Fatalf("expected nil env to stay nil, got %#v %v", got, err)
		}
		if _, err := renderEnv(map[string]string{"BROKEN": "${1+}"}, ctx); err == nil {
			t.Fatal("expected env render error")
		}
	})
}

func TestShouldCoverDispatchEdgeBranches(t *testing.T) {
	baseDir := t.TempDir()
	extensionDir := filepath.Join(baseDir, ".agentflow", "extensions", "jira")
	if err := os.MkdirAll(extensionDir, 0o755); err != nil {
		t.Fatal(err)
	}
	scriptPath := filepath.Join(extensionDir, "main.ts")
	if err := os.WriteFile(scriptPath, []byte("export default {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	nestedScriptDir := filepath.Join(extensionDir, "nested")
	if err := os.MkdirAll(nestedScriptDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extensionDir, "payload.txt"), []byte("secret-value"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Run("covers_transform_bash_agent_and_extension_error_paths", func(t *testing.T) {
		events := &testEventSink{}
		state := newExecutionState(
			"dispatch-1",
			coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "dispatch-flow"}},
			map[string]any{"name": "agentflow"},
			map[string]any{},
			corerun.NewSecretMasker(map[string]any{"secret": "redacted"}),
			time.Now(),
		)
		state.baseWorkingDir = baseDir
		state.global = semaphore.NewWeighted(1)

		e := &Executor{svc: Services{Events: events, Extensions: &mockExtensionRunner{}}}
		if _, status, err := dispatchTransformNode(context.Background(), e, state, coreworkflow.NodeSpec{ID: "bad", Kind: coreworkflow.NodeKindTransform, Operation: "unknown", Input: "value"}, state.evalContext(nil, nil, nil), "", nil, nil, nil, 1); err == nil || status != corerun.NodeFailed {
			t.Fatalf("expected transform operation error, got status=%s err=%v", status, err)
		}
		if _, status, err := dispatchTransformNode(context.Background(), e, state, coreworkflow.NodeSpec{ID: "bad", Kind: coreworkflow.NodeKindTransform, Operation: "merge", Input: "${1+}"}, state.evalContext(nil, nil, nil), "", nil, nil, nil, 1); err == nil || status != corerun.NodeFailed {
			t.Fatalf("expected transform template error, got status=%s err=%v", status, err)
		}

		if _, status, err := dispatchBashNode(context.Background(), &Executor{svc: Services{Shell: &scriptedShellRunner{}}}, state, coreworkflow.NodeSpec{ID: "shell", Kind: coreworkflow.NodeKindBash, Command: "${1+}"}, state.evalContext(nil, nil, nil), "inst", nil, nil, nil, 1); err == nil || status != corerun.NodeFailed || !strings.Contains(err.Error(), "template expression") {
			t.Fatalf("expected bash render error, got status=%s err=%v", status, err)
		}

		bash := &Executor{svc: Services{Shell: &scriptedShellRunner{runFn: func(_ context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
			return coreports.ShellResult{}, errors.New("shell failed")
		}}}}
		if _, status, err := dispatchBashNode(context.Background(), bash, state, coreworkflow.NodeSpec{ID: "shell", Kind: coreworkflow.NodeKindBash, Command: "echo ${inputs.name}"}, state.evalContext(nil, nil, nil), "inst", nil, nil, nil, 1); err == nil || status != corerun.NodeFailed || !strings.Contains(err.Error(), "shell failed") {
			t.Fatalf("expected shell error, got status=%s err=%v", status, err)
		}

		exitCode := &Executor{svc: Services{Shell: &scriptedShellRunner{runFn: func(_ context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
			return coreports.ShellResult{ExitCode: 7}, nil
		}}}}
		if _, status, err := dispatchBashNode(context.Background(), exitCode, state, coreworkflow.NodeSpec{ID: "shell", Kind: coreworkflow.NodeKindBash, Command: "echo ${inputs.name}"}, state.evalContext(nil, nil, nil), "inst", nil, nil, nil, 1); err == nil || status != corerun.NodeFailed || !strings.Contains(err.Error(), "command exited with code 7") {
			t.Fatalf("expected non-zero exit code error, got status=%s err=%v", status, err)
		}

		if _, status, err := dispatchExtensionNode(context.Background(), e, state, coreworkflow.NodeSpec{ID: "ext", Kind: coreworkflow.NodeKindExtension, Extension: "jira", Script: "main.ts", With: map[string]any{"bad": "${1+}"}}, state.evalContext(nil, nil, nil), "", nil, nil, nil, 1); err == nil || status != corerun.NodeFailed || !strings.Contains(err.Error(), "with:") {
			t.Fatalf("expected extension with error, got status=%s err=%v", status, err)
		}
		if _, status, err := dispatchExtensionNode(context.Background(), e, state, coreworkflow.NodeSpec{ID: "ext", Kind: coreworkflow.NodeKindExtension, Extension: "jira", Script: "main.ts", Env: map[string]string{"BAD": "${1+}"}}, state.evalContext(nil, nil, nil), "", nil, nil, nil, 1); err == nil || status != corerun.NodeFailed || !strings.Contains(err.Error(), "env:") {
			t.Fatalf("expected extension env error, got status=%s err=%v", status, err)
		}

		if _, status, err := dispatchExtensionNode(context.Background(), &Executor{svc: Services{}}, state, coreworkflow.NodeSpec{ID: "ext", Kind: coreworkflow.NodeKindExtension, Extension: "jira", Script: "main.ts"}, state.evalContext(nil, nil, nil), "", nil, nil, nil, 1); err == nil || status != corerun.NodeFailed || !strings.Contains(err.Error(), "extension runner is not configured") {
			t.Fatalf("expected missing runner error, got status=%s err=%v", status, err)
		}
		if _, status, err := dispatchExtensionNode(context.Background(), e, state, coreworkflow.NodeSpec{ID: "ext", Kind: coreworkflow.NodeKindExtension, Extension: "jira", Script: "../escape.ts"}, state.evalContext(nil, nil, nil), "", nil, nil, nil, 1); err == nil || status != corerun.NodeFailed || !strings.Contains(err.Error(), "must not escape") {
			t.Fatalf("expected extension script error, got status=%s err=%v", status, err)
		}
	})

	t.Run("covers_extension_directory_resolution_script_validation_and_default_runtime", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		homeExtension := filepath.Join(home, ".agentflow", "extensions", "jira")
		if err := os.MkdirAll(homeExtension, 0o755); err != nil {
			t.Fatal(err)
		}
		if resolved, err := resolveExtensionDir(t.TempDir(), "jira"); err != nil || resolved != homeExtension {
			t.Fatalf("expected home extension fallback, got %q %v", resolved, err)
		}
		if _, err := resolveExtensionDir(t.TempDir(), "missing"); err == nil {
			t.Fatal("expected missing extension error")
		}

		if _, err := resolveExtensionScript(extensionDir, "../escape.ts"); err == nil || !strings.Contains(err.Error(), "must not escape") {
			t.Fatalf("expected escape rejection, got %v", err)
		}
		if _, err := resolveExtensionScript(extensionDir, "missing.ts"); err == nil || !strings.Contains(err.Error(), "not found") {
			t.Fatalf("expected missing script error, got %v", err)
		}
		if _, err := resolveExtensionScript(extensionDir, "nested"); err == nil || !strings.Contains(err.Error(), "is a directory") {
			t.Fatalf("expected directory rejection, got %v", err)
		}

		agent := &mockAgentProvider{result: coreports.AgentResult{Text: "resolved", Usage: &coreports.Usage{InputTokens: 1, OutputTokens: 2, TotalTokens: 3}, Metadata: map[string]any{"claude_cost_usd": 1.25}}}
		events := &testEventSink{}
		executor := &Executor{svc: Services{
			Events: events,
			Agents: coreports.NewStaticAgentProviderRegistry(map[string]coreports.AgentProvider{"codex": agent}),
		}}
		state := newExecutionState("dispatch-2", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "dispatch-flow"}}, map[string]any{"name": "agentflow", "token": "secret"}, map[string]any{}, corerun.NewSecretMasker(map[string]any{"secret": "redacted"}), time.Now())
		state.baseWorkingDir = baseDir

		out, status, err := dispatchAgentNode(context.Background(), executor, state, coreworkflow.NodeSpec{
			ID:       "agent",
			Kind:     coreworkflow.NodeKindAgent,
			Prompt:   "hello ${inputs.name}",
			Model:    "sonnet",
			Provider: "",
			Env:      map[string]string{"TOKEN": "${inputs.token}"},
		}, state.evalContext(nil, nil, nil), "", nil, nil, nil, 1)
		if err != nil || status != corerun.NodeSuccess || out.Output != "resolved" {
			t.Fatalf("expected agent success, got output=%#v status=%s err=%v", out.Output, status, err)
		}
		if len(events.events) == 0 || events.events[len(events.events)-1].Type != "agent.usage" {
			t.Fatalf("expected agent usage event, got %#v", events.events)
		}
		if got := events.events[len(events.events)-1].Data["cost_usd"]; got != 1.25 {
			t.Fatalf("expected claude cost metadata to win, got %#v", got)
		}

		agent.result = coreports.AgentResult{Text: "resolved", Usage: &coreports.Usage{InputTokens: 1, OutputTokens: 2, TotalTokens: 3}, Metadata: map[string]any{"cost_usd": 2.5}}
		if _, status, err := dispatchAgentNode(context.Background(), executor, state, coreworkflow.NodeSpec{ID: "agent", Kind: coreworkflow.NodeKindAgent, Prompt: "hello ${inputs.name}", Model: "sonnet"}, state.evalContext(nil, nil, nil), "", nil, nil, nil, 1); err != nil || status != corerun.NodeSuccess {
			t.Fatalf("expected second agent success, got status=%s err=%v", status, err)
		}
		if got := events.events[len(events.events)-1].Data["cost_usd"]; got != 2.5 {
			t.Fatalf("expected cost_usd metadata to be used, got %#v", got)
		}
	})

	t.Run("covers_missing_provider_and_prompt_errors", func(t *testing.T) {
		state := newExecutionState("dispatch-3", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "dispatch-flow"}}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), time.Now())
		state.baseWorkingDir = baseDir

		if _, status, err := dispatchAgentNode(context.Background(), &Executor{svc: Services{Agents: coreports.NewStaticAgentProviderRegistry(map[string]coreports.AgentProvider{})}}, state, coreworkflow.NodeSpec{ID: "agent", Kind: coreworkflow.NodeKindAgent, Prompt: "hello"}, state.evalContext(nil, nil, nil), "", nil, nil, nil, 1); err == nil || status != corerun.NodeFailed || !strings.Contains(err.Error(), "unknown agent provider") {
			t.Fatalf("expected missing provider error, got status=%s err=%v", status, err)
		}
		if _, status, err := dispatchAgentNode(context.Background(), &Executor{svc: Services{Agents: coreports.NewStaticAgentProviderRegistry(map[string]coreports.AgentProvider{"codex": &mockAgentProvider{}})}}, state, coreworkflow.NodeSpec{ID: "agent", Kind: coreworkflow.NodeKindAgent, Prompt: "${1+}"}, state.evalContext(nil, nil, nil), "", nil, nil, nil, 1); err == nil || status != corerun.NodeFailed || !strings.Contains(err.Error(), "template expression") {
			t.Fatalf("expected prompt template error, got status=%s err=%v", status, err)
		}
		if _, status, err := dispatchAgentNode(context.Background(), &Executor{svc: Services{Agents: coreports.NewStaticAgentProviderRegistry(map[string]coreports.AgentProvider{"codex": &mockAgentProvider{err: errors.New("provider failed")}})}}, state, coreworkflow.NodeSpec{ID: "agent", Kind: coreworkflow.NodeKindAgent, Prompt: "hello"}, state.evalContext(nil, nil, nil), "", nil, nil, nil, 1); err == nil || status != corerun.NodeFailed || !strings.Contains(err.Error(), "provider failed") {
			t.Fatalf("expected provider run error, got status=%s err=%v", status, err)
		}
	})

	t.Run("covers_render_env_and_extension_runner_failure_paths", func(t *testing.T) {
		extRunner := &mockExtensionRunner{err: errors.New("adapter failed"), result: coreports.ExtensionResult{ExitCode: -1}}
		e := &Executor{svc: Services{Extensions: extRunner}}
		state := newExecutionState("dispatch-4", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "dispatch-flow"}}, map[string]any{"name": "agentflow"}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), time.Now())
		state.baseWorkingDir = baseDir

		if _, status, err := dispatchExtensionNode(context.Background(), e, state, coreworkflow.NodeSpec{ID: "ext", Kind: coreworkflow.NodeKindExtension, Extension: "missing", Script: "main.ts"}, state.evalContext(nil, nil, nil), "", nil, nil, nil, 1); err == nil || status != corerun.NodeFailed || !strings.Contains(err.Error(), "not found") {
			t.Fatalf("expected missing extension error, got status=%s err=%v", status, err)
		}

		// Reuse the loaded extension directory for the remaining branches.
		if _, status, err := dispatchExtensionNode(context.Background(), e, state, coreworkflow.NodeSpec{ID: "ext", Kind: coreworkflow.NodeKindExtension, Extension: "jira", Script: "main.ts", Runtime: "", Mode: "", With: map[string]any{"name": "${inputs.name}", "nested": []any{"${inputs.name}", map[string]any{"value": "${inputs.name}"}}, "count": 3}, Env: map[string]string{"TOKEN": "${inputs.name}"}}, state.evalContext(nil, nil, nil), "instance-1", nil, nil, nil, 1); err == nil || status != corerun.NodeFailed || !strings.Contains(err.Error(), "adapter failed") {
			t.Fatalf("expected runner error, got status=%s err=%v", status, err)
		}
		if extRunner.req.Runtime != "bun" || extRunner.req.Mode != "oneshot" {
			t.Fatalf("expected default runtime and mode, got %#v", extRunner.req)
		}
		if extRunner.req.Env["TOKEN"] != "agentflow" {
			t.Fatalf("expected rendered env value, got %#v", extRunner.req.Env)
		}
		withValues := extRunner.req.Payload["with"].(map[string]any)
		if withValues["count"] != 3 {
			t.Fatalf("expected default branch in evalTemplateAny, got %#v", withValues)
		}
		nested := withValues["nested"].([]any)
		if nested[0] != "agentflow" {
			t.Fatalf("expected nested slice rendering, got %#v", nested)
		}
	})

	t.Run("covers_eval_template_any_recursive_error_paths", func(t *testing.T) {
		ctx := coreworkflow.EvalContext{Inputs: map[string]any{"name": "agentflow"}}
		if _, err := evalTemplateAny([]any{"ok", "${1+}"}, ctx); err == nil || !strings.Contains(err.Error(), "[1]:") {
			t.Fatalf("expected nested slice template error, got %v", err)
		}
		if _, err := evalTemplateAny(map[string]any{"bad": "${1+}"}, ctx); err == nil || !strings.Contains(err.Error(), "bad:") {
			t.Fatalf("expected nested map template error, got %v", err)
		}
	})
}

func TestShouldCoverWorktreeBranches(t *testing.T) {
	ctx := context.Background()
	baseDir := t.TempDir()
	workingDir := filepath.Join(baseDir, "destination")
	if err := os.MkdirAll(workingDir, 0o755); err != nil {
		t.Fatal(err)
	}
	worktreeDir := filepath.Join(baseDir, "worktree")
	if err := os.MkdirAll(worktreeDir, 0o755); err != nil {
		t.Fatal(err)
	}

	plan := coreworkflow.ExecutionPlan{
		Workflow: coreworkflow.WorkflowSpec{
			Name: "worktree-flow",
			Worktree: coreworkflow.WorktreeSpec{
				Enabled: true,
				Merge:   coreworkflow.WorktreeMergeSpec{OnConflict: "agent"},
			},
		},
	}

	t.Run("finalize_worktree_covers_status_diff_apply_and_save_branches", func(t *testing.T) {
		mkState := func() *ExecutionState {
			state := newExecutionState("wt-1", plan, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), time.Now())
			state.worktreeEnabled = true
			state.worktreeProvider = "git"
			state.worktreeAgentProvider = "codex"
			state.worktree = coreports.Worktree{ID: "wt-1", Name: "worktree-flow", Path: worktreeDir, Branch: "feature", BaseCommit: "base-1", WorkflowName: "worktree-flow"}
			state.worktreePath = worktreeDir
			state.destinationWorkingDir = workingDir
			state.baseWorkingDir = worktreeDir
			return state
		}

		t.Run("returns_error_when_git_provider_is_missing", func(t *testing.T) {
			e := &Executor{svc: Services{Runs: newTestRunRepository(t.TempDir()), Shell: &scriptedShellRunner{}, Worktrees: coreports.NewStaticWorktreeProviderRegistry(map[string]coreports.WorktreeProvider{})}}
			if _, err := e.finalizeWorktree(ctx, mkState()); err == nil || !strings.Contains(err.Error(), "not available during finalize") {
				t.Fatalf("expected missing provider error, got %v", err)
			}
		})

		t.Run("returns_error_when_status_lookup_fails", func(t *testing.T) {
			provider := &scriptedWorktreeProvider{statusFn: func(context.Context, coreports.Worktree) (coreports.WorktreeStatus, error) {
				return coreports.WorktreeStatus{}, errors.New("status failed")
			}}
			e := &Executor{svc: Services{Runs: newTestRunRepository(t.TempDir()), Shell: &scriptedShellRunner{}, Worktrees: coreports.NewStaticWorktreeProviderRegistry(map[string]coreports.WorktreeProvider{"git": provider})}}
			if _, err := e.finalizeWorktree(ctx, mkState()); err == nil || !strings.Contains(err.Error(), "status failed") {
				t.Fatalf("expected status error, got %v", err)
			}
		})

		t.Run("returns_no_changes_when_worktree_is_clean", func(t *testing.T) {
			provider := &scriptedWorktreeProvider{statusFn: func(context.Context, coreports.Worktree) (coreports.WorktreeStatus, error) {
				return coreports.WorktreeStatus{Clean: true}, nil
			}}
			e := &Executor{svc: Services{Runs: newTestRunRepository(t.TempDir()), Shell: &scriptedShellRunner{}, Worktrees: coreports.NewStaticWorktreeProviderRegistry(map[string]coreports.WorktreeProvider{"git": provider})}}
			meta, err := e.finalizeWorktree(ctx, mkState())
			if err != nil {
				t.Fatalf("finalize failed: %v", err)
			}
			if meta.MergeStatus != corerun.WorktreeMergeNoChanges {
				t.Fatalf("expected no changes status, got %#v", meta)
			}
		})

		t.Run("returns_error_when_diff_lookup_fails", func(t *testing.T) {
			provider := &scriptedWorktreeProvider{
				statusFn: func(context.Context, coreports.Worktree) (coreports.WorktreeStatus, error) {
					return coreports.WorktreeStatus{Clean: false}, nil
				},
				diffFn: func(context.Context, coreports.Worktree) (coreports.ChangeSet, error) {
					return coreports.ChangeSet{}, errors.New("diff failed")
				},
			}
			e := &Executor{svc: Services{Runs: newTestRunRepository(t.TempDir()), Shell: &scriptedShellRunner{}, Worktrees: coreports.NewStaticWorktreeProviderRegistry(map[string]coreports.WorktreeProvider{"git": provider})}}
			if _, err := e.finalizeWorktree(ctx, mkState()); err == nil || !strings.Contains(err.Error(), "diff failed") {
				t.Fatalf("expected diff error, got %v", err)
			}
		})

		t.Run("returns_no_changes_when_diff_is_empty", func(t *testing.T) {
			provider := &scriptedWorktreeProvider{
				statusFn: func(context.Context, coreports.Worktree) (coreports.WorktreeStatus, error) {
					return coreports.WorktreeStatus{Clean: false}, nil
				},
				diffFn: func(context.Context, coreports.Worktree) (coreports.ChangeSet, error) {
					return coreports.ChangeSet{Empty: true}, nil
				},
			}
			e := &Executor{svc: Services{Runs: newTestRunRepository(t.TempDir()), Shell: &scriptedShellRunner{}, Worktrees: coreports.NewStaticWorktreeProviderRegistry(map[string]coreports.WorktreeProvider{"git": provider})}}
			meta, err := e.finalizeWorktree(ctx, mkState())
			if err != nil {
				t.Fatalf("finalize failed: %v", err)
			}
			if meta.MergeStatus != corerun.WorktreeMergeNoChanges {
				t.Fatalf("expected empty diff to short-circuit, got %#v", meta)
			}
		})

		t.Run("returns_error_when_diff_patch_cannot_be_saved", func(t *testing.T) {
			repo := newTestRunRepository(t.TempDir())
			repo.saveArtifactFn = func(context.Context, string, corerun.Artifact, []byte) error {
				return errors.New("artifact failed")
			}
			provider := &scriptedWorktreeProvider{
				statusFn: func(context.Context, coreports.Worktree) (coreports.WorktreeStatus, error) {
					return coreports.WorktreeStatus{Clean: false}, nil
				},
				diffFn: func(context.Context, coreports.Worktree) (coreports.ChangeSet, error) {
					return coreports.ChangeSet{Empty: false, Diff: "diff --git a/file b/file\n", Files: []coreports.FileChange{{Path: "file", Status: "M"}}}, nil
				},
			}
			e := &Executor{svc: Services{Runs: repo, Shell: &scriptedShellRunner{}, Worktrees: coreports.NewStaticWorktreeProviderRegistry(map[string]coreports.WorktreeProvider{"git": provider})}}
			if _, err := e.finalizeWorktree(ctx, mkState()); err == nil || !strings.Contains(err.Error(), "failed to save diff.patch") {
				t.Fatalf("expected diff save error, got %v", err)
			}
		})

		t.Run("returns_error_for_structural_and_recoverable_apply_failures", func(t *testing.T) {
			t.Run("structural", func(t *testing.T) {
				provider := &scriptedWorktreeProvider{
					statusFn: func(context.Context, coreports.Worktree) (coreports.WorktreeStatus, error) {
						return coreports.WorktreeStatus{Clean: false}, nil
					},
					diffFn: func(context.Context, coreports.Worktree) (coreports.ChangeSet, error) {
						return coreports.ChangeSet{Empty: false, Diff: "diff", Files: []coreports.FileChange{{Path: "file", Status: "M"}}}, nil
					},
					applyFn: func(context.Context, coreports.ApplyWorktreeRequest) (coreports.MergeResult, error) {
						return coreports.MergeResult{Conflicts: []coreports.Conflict{{Path: "file", Reason: "structural"}}}, coreports.ErrWorktreeStructural
					},
				}
				e := &Executor{svc: Services{Runs: newTestRunRepository(t.TempDir()), Shell: &scriptedShellRunner{}, Worktrees: coreports.NewStaticWorktreeProviderRegistry(map[string]coreports.WorktreeProvider{"git": provider})}}
				if _, err := e.finalizeWorktree(ctx, mkState()); err == nil || !strings.Contains(err.Error(), "structural error") {
					t.Fatalf("expected structural error, got %v", err)
				}
			})

			t.Run("recoverable_with_missing_agent_provider", func(t *testing.T) {
				provider := &scriptedWorktreeProvider{
					statusFn: func(context.Context, coreports.Worktree) (coreports.WorktreeStatus, error) {
						return coreports.WorktreeStatus{Clean: false}, nil
					},
					diffFn: func(context.Context, coreports.Worktree) (coreports.ChangeSet, error) {
						return coreports.ChangeSet{Empty: false, Diff: "diff", Files: []coreports.FileChange{{Path: "file", Status: "M"}}}, nil
					},
					applyFn: func(context.Context, coreports.ApplyWorktreeRequest) (coreports.MergeResult, error) {
						return coreports.MergeResult{Conflicts: []coreports.Conflict{{Path: "file", Reason: "conflict"}}}, coreports.ErrWorktreeRecoverable
					},
				}
				repo := newTestRunRepository(t.TempDir())
				e := &Executor{svc: Services{Runs: repo, Shell: &scriptedShellRunner{runFn: func(_ context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
					if strings.Contains(req.Command, "git rev-parse HEAD") {
						return coreports.ShellResult{Stdout: "dest-head\n", ExitCode: 0}, nil
					}
					return coreports.ShellResult{ExitCode: 0}, nil
				}}, Agents: coreports.NewStaticAgentProviderRegistry(map[string]coreports.AgentProvider{}), Worktrees: coreports.NewStaticWorktreeProviderRegistry(map[string]coreports.WorktreeProvider{"git": provider})}}
				_, err := e.finalizeWorktree(ctx, mkState())
				if err == nil || !strings.Contains(err.Error(), "worktree agent provider") {
					t.Fatalf("expected resolution provider error, got %v", err)
				}
			})
		})
	})

	t.Run("covers_worktree_resolution_and_validation_paths", func(t *testing.T) {
		makeState := func() *ExecutionState {
			state := newExecutionState("wt-resolve", plan, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), time.Now())
			state.worktreeEnabled = true
			state.worktreeProvider = "git"
			state.worktreeAgentProvider = "codex"
			state.worktree = coreports.Worktree{ID: "wt-1", Name: "worktree-flow", Path: worktreeDir, Branch: "feature", BaseCommit: "base-1", WorkflowName: "worktree-flow"}
			state.worktreePath = worktreeDir
			state.destinationWorkingDir = workingDir
			state.baseWorkingDir = worktreeDir
			return state
		}

		t.Run("initial_metadata_uses_workflow_name_when_worktree_name_is_empty", func(t *testing.T) {
			state := makeState()
			state.worktree.Name = ""
			meta := (&Executor{svc: Services{Shell: &scriptedShellRunner{}}}).initialWorktreeMetadata(ctx, state)
			if meta.Name != "worktree-flow" {
				t.Fatalf("expected fallback worktree name, got %#v", meta)
			}
		})

		t.Run("current_git_head_returns_empty_without_shell_or_working_directory", func(t *testing.T) {
			e := &Executor{}
			if got := e.currentGitHead(ctx, ""); got != "" {
				t.Fatalf("expected empty git head without shell, got %q", got)
			}
		})

		t.Run("destination_status_reports_runner_errors_and_success", func(t *testing.T) {
			e := &Executor{}
			if _, _, err := e.destinationPorcelainStatus(ctx, workingDir); err == nil {
				t.Fatal("expected missing shell error")
			}
			e = &Executor{svc: Services{Shell: &scriptedShellRunner{runFn: func(_ context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
				return coreports.ShellResult{ExitCode: 1, Stderr: "status failed"}, nil
			}}}}
			if _, _, err := e.destinationPorcelainStatus(ctx, workingDir); err == nil || !strings.Contains(err.Error(), "status failed") {
				t.Fatalf("expected status error, got %v", err)
			}
			e = &Executor{svc: Services{Shell: &scriptedShellRunner{runFn: func(_ context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
				return coreports.ShellResult{Stdout: "clean\n", ExitCode: 0}, nil
			}}}}
			if got, _, err := e.destinationPorcelainStatus(ctx, workingDir); err != nil || got != "clean\n" {
				t.Fatalf("expected status success, got %q %v", got, err)
			}
		})

		t.Run("validate_destination_after_resolution_covers_unresolved_state_and_diff_errors", func(t *testing.T) {
			e := &Executor{svc: Services{Shell: &scriptedShellRunner{runFn: func(ctx context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
				switch req.Command {
				case "git rev-parse --verify MERGE_HEAD":
					return coreports.ShellResult{ExitCode: 0}, nil
				default:
					return coreports.ShellResult{ExitCode: 1}, nil
				}
			}}}}
			if _, _, err := e.validateDestinationAfterResolution(ctx, workingDir, "", ""); err == nil || !strings.Contains(err.Error(), "unresolved git state") {
				t.Fatalf("expected unresolved state error, got %v", err)
			}

			e = &Executor{svc: Services{Shell: &scriptedShellRunner{runFn: func(ctx context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
				switch req.Command {
				case "git rev-parse --verify MERGE_HEAD", "git rev-parse --verify REBASE_HEAD", "git rev-parse --verify CHERRY_PICK_HEAD", "git rev-parse --verify REVERT_HEAD":
					return coreports.ShellResult{ExitCode: 1}, nil
				case "git status --porcelain=v1":
					return coreports.ShellResult{Stdout: " M file\n", ExitCode: 0}, nil
				case "git diff --cached --name-only":
					return coreports.ShellResult{ExitCode: 1, Stderr: "cached failed"}, nil
				default:
					return coreports.ShellResult{Stdout: "head\n", ExitCode: 0}, nil
				}
			}}}}
			if _, _, err := e.validateDestinationAfterResolution(ctx, workingDir, "", ""); err == nil || !strings.Contains(err.Error(), "staged destination diff") {
				t.Fatalf("expected staged diff error, got %v", err)
			}

			e = &Executor{svc: Services{Shell: &scriptedShellRunner{runFn: func(ctx context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
				switch req.Command {
				case "git rev-parse --verify MERGE_HEAD", "git rev-parse --verify REBASE_HEAD", "git rev-parse --verify CHERRY_PICK_HEAD", "git rev-parse --verify REVERT_HEAD":
					return coreports.ShellResult{ExitCode: 1}, nil
				case "git status --porcelain=v1":
					return coreports.ShellResult{Stdout: "", ExitCode: 0}, nil
				case "git diff --cached --name-only":
					return coreports.ShellResult{Stdout: "", ExitCode: 0}, nil
				case "git diff --name-only":
					return coreports.ShellResult{ExitCode: 1, Stderr: "diff failed"}, nil
				default:
					return coreports.ShellResult{Stdout: "head\n", ExitCode: 0}, nil
				}
			}}}}
			if _, _, err := e.validateDestinationAfterResolution(ctx, workingDir, "", ""); err == nil || !strings.Contains(err.Error(), "destination diff") {
				t.Fatalf("expected diff validation error, got %v", err)
			}

			e = &Executor{svc: Services{Shell: &scriptedShellRunner{runFn: func(ctx context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
				switch req.Command {
				case "git rev-parse --verify MERGE_HEAD", "git rev-parse --verify REBASE_HEAD", "git rev-parse --verify CHERRY_PICK_HEAD", "git rev-parse --verify REVERT_HEAD":
					return coreports.ShellResult{ExitCode: 1}, nil
				case "git status --porcelain=v1":
					return coreports.ShellResult{Stdout: "", ExitCode: 0}, nil
				case "git diff --cached --name-only":
					return coreports.ShellResult{Stdout: "", ExitCode: 0}, nil
				case "git diff --name-only":
					return coreports.ShellResult{Stdout: "", ExitCode: 0}, nil
				case "git rev-parse HEAD":
					return coreports.ShellResult{ExitCode: 1, Stderr: "head failed"}, nil
				default:
					return coreports.ShellResult{ExitCode: 0}, nil
				}
			}}}}
			if _, _, err := e.validateDestinationAfterResolution(ctx, workingDir, "", ""); err == nil || !strings.Contains(err.Error(), "destination head") {
				t.Fatalf("expected head validation error, got %v", err)
			}

			e = &Executor{svc: Services{Shell: &scriptedShellRunner{runFn: func(ctx context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
				switch req.Command {
				case "git rev-parse --verify MERGE_HEAD", "git rev-parse --verify REBASE_HEAD", "git rev-parse --verify CHERRY_PICK_HEAD", "git rev-parse --verify REVERT_HEAD":
					return coreports.ShellResult{ExitCode: 1}, nil
				case "git status --porcelain=v1":
					return coreports.ShellResult{Stdout: "", ExitCode: 0}, nil
				case "git diff --cached --name-only":
					return coreports.ShellResult{Stdout: "", ExitCode: 0}, nil
				case "git diff --name-only":
					return coreports.ShellResult{Stdout: "", ExitCode: 0}, nil
				case "git rev-parse HEAD":
					return coreports.ShellResult{Stdout: "new-head\n", ExitCode: 0}, nil
				default:
					return coreports.ShellResult{Stdout: "unexpected", ExitCode: 0}, nil
				}
			}}}}
			resolved, commands, err := e.validateDestinationAfterResolution(ctx, workingDir, "old-head", "before-head")
			if err != nil || !resolved || len(commands) == 0 {
				t.Fatalf("expected resolved destination, got resolved=%v commands=%#v err=%v", resolved, commands, err)
			}
		})

		t.Run("request_worktree_resolution_covers_provider_errors_and_outcome_paths", func(t *testing.T) {
			changeSet := coreports.ChangeSet{Files: []coreports.FileChange{{Path: "file.txt", Status: "M"}}}
			meta := corerun.WorktreeMetadata{
				Enabled:                 true,
				BaseCommit:              "base-1",
				Destination:             workingDir,
				WorktreePath:            worktreeDir,
				DestinationCommitBefore: "old-head",
				ChangedFiles:            []corerun.WorktreeChangedFile{{Path: "file.txt", Status: "M"}},
				Conflicts:               []corerun.WorktreeConflict{{Path: "file.txt", Reason: "conflict"}},
			}

			t.Run("returns_error_when_agent_provider_is_missing", func(t *testing.T) {
				e := &Executor{svc: Services{Shell: &scriptedShellRunner{}, Agents: coreports.NewStaticAgentProviderRegistry(map[string]coreports.AgentProvider{})}}
				state := makeState()
				state.worktreeAgentProvider = "missing"
				if _, err := e.requestWorktreeResolution(ctx, state, meta, changeSet); err == nil || !strings.Contains(err.Error(), "not available for resolution") {
					t.Fatalf("expected provider error, got %v", err)
				}
			})

			t.Run("returns_error_when_destination_status_cannot_be_read", func(t *testing.T) {
				e := &Executor{svc: Services{
					Shell: &scriptedShellRunner{runFn: func(_ context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
						if req.Command == "git rev-parse HEAD" {
							return coreports.ShellResult{Stdout: "old-head\n", ExitCode: 0}, nil
						}
						if req.Command == "git status --porcelain=v1" {
							return coreports.ShellResult{ExitCode: 1, Stderr: "status failed"}, nil
						}
						return coreports.ShellResult{ExitCode: 1}, nil
					}},
					Agents: coreports.NewStaticAgentProviderRegistry(map[string]coreports.AgentProvider{"codex": &mockAgentProvider{result: coreports.AgentResult{Text: "resolved"}}}),
				}}
				state := makeState()
				if _, err := e.requestWorktreeResolution(ctx, state, meta, changeSet); err == nil || !strings.Contains(err.Error(), "status failed") {
					t.Fatalf("expected destination status error, got %v", err)
				}
			})

			t.Run("returns_error_when_agent_run_fails", func(t *testing.T) {
				e := &Executor{svc: Services{
					Shell: &scriptedShellRunner{runFn: func(_ context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
						switch req.Command {
						case "git rev-parse HEAD":
							return coreports.ShellResult{Stdout: "old-head\n", ExitCode: 0}, nil
						case "git status --porcelain=v1":
							return coreports.ShellResult{Stdout: "", ExitCode: 0}, nil
						default:
							return coreports.ShellResult{ExitCode: 1}, nil
						}
					}},
					Agents: coreports.NewStaticAgentProviderRegistry(map[string]coreports.AgentProvider{"codex": &mockAgentProvider{err: errors.New("agent failed")}}),
				}}
				state := makeState()
				if _, err := e.requestWorktreeResolution(ctx, state, meta, changeSet); err == nil || !strings.Contains(err.Error(), "agent failed") {
					t.Fatalf("expected agent error, got %v", err)
				}
			})

			t.Run("returns_error_when_validation_detects_unresolved_state", func(t *testing.T) {
				e := &Executor{svc: Services{
					Shell: &scriptedShellRunner{runFn: func(_ context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
						switch req.Command {
						case "git rev-parse HEAD":
							return coreports.ShellResult{Stdout: "old-head\n", ExitCode: 0}, nil
						case "git status --porcelain=v1":
							return coreports.ShellResult{Stdout: "", ExitCode: 0}, nil
						case "git diff --cached --name-only":
							return coreports.ShellResult{Stdout: "", ExitCode: 0}, nil
						case "git diff --name-only":
							return coreports.ShellResult{Stdout: "", ExitCode: 0}, nil
						case "git rev-parse --verify MERGE_HEAD":
							return coreports.ShellResult{ExitCode: 0}, nil
						default:
							return coreports.ShellResult{ExitCode: 1}, nil
						}
					}},
					Agents: coreports.NewStaticAgentProviderRegistry(map[string]coreports.AgentProvider{"codex": &mockAgentProvider{result: coreports.AgentResult{Text: "resolved"}}}),
				}}
				state := makeState()
				if _, err := e.requestWorktreeResolution(ctx, state, meta, changeSet); err == nil || !strings.Contains(err.Error(), "unresolved git state") {
					t.Fatalf("expected validation error, got %v", err)
				}
			})

			t.Run("returns_failed_metadata_when_validation_detects_no_changes", func(t *testing.T) {
				e := &Executor{svc: Services{
					Shell: &scriptedShellRunner{runFn: func(_ context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
						switch req.Command {
						case "git rev-parse HEAD":
							return coreports.ShellResult{Stdout: "old-head\n", ExitCode: 0}, nil
						case "git status --porcelain=v1":
							return coreports.ShellResult{Stdout: "", ExitCode: 0}, nil
						case "git diff --cached --name-only":
							return coreports.ShellResult{Stdout: "", ExitCode: 0}, nil
						case "git diff --name-only":
							return coreports.ShellResult{Stdout: "", ExitCode: 0}, nil
						case "git rev-parse --verify MERGE_HEAD", "git rev-parse --verify REBASE_HEAD", "git rev-parse --verify CHERRY_PICK_HEAD", "git rev-parse --verify REVERT_HEAD":
							return coreports.ShellResult{ExitCode: 1}, nil
						default:
							return coreports.ShellResult{ExitCode: 0}, nil
						}
					}},
					Agents: coreports.NewStaticAgentProviderRegistry(map[string]coreports.AgentProvider{"codex": &mockAgentProvider{result: coreports.AgentResult{Text: "resolved"}}}),
				}}
				state := makeState()
				metaOut, err := e.requestWorktreeResolution(ctx, state, meta, changeSet)
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if metaOut.AgentResolutionStatus != corerun.WorktreeAgentResolutionFailed || metaOut.AgentResolutionError == "" {
					t.Fatalf("expected failed agent resolution metadata, got %#v", metaOut)
				}
			})

			t.Run("returns_resolved_metadata_when_destination_changes_are_detected", func(t *testing.T) {
				headCalls := 0
				repo := newTestRunRepository(t.TempDir())
				e := &Executor{svc: Services{
					Runs: repo,
					Shell: &scriptedShellRunner{runFn: func(_ context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
						switch req.Command {
						case "git rev-parse HEAD":
							headCalls++
							if headCalls == 1 {
								return coreports.ShellResult{Stdout: "old-head\n", ExitCode: 0}, nil
							}
							return coreports.ShellResult{Stdout: "new-head\n", ExitCode: 0}, nil
						case "git status --porcelain=v1":
							return coreports.ShellResult{Stdout: " M file\n", ExitCode: 0}, nil
						case "git diff --cached --name-only":
							return coreports.ShellResult{Stdout: "", ExitCode: 0}, nil
						case "git diff --name-only":
							return coreports.ShellResult{Stdout: "", ExitCode: 0}, nil
						case "git rev-parse --verify MERGE_HEAD", "git rev-parse --verify REBASE_HEAD", "git rev-parse --verify CHERRY_PICK_HEAD", "git rev-parse --verify REVERT_HEAD":
							return coreports.ShellResult{ExitCode: 1}, nil
						default:
							return coreports.ShellResult{ExitCode: 0}, nil
						}
					}},
					Agents: coreports.NewStaticAgentProviderRegistry(map[string]coreports.AgentProvider{"codex": &mockAgentProvider{result: coreports.AgentResult{Text: "resolved"}}}),
				}}
				state := makeState()
				metaOut, err := e.requestWorktreeResolution(ctx, state, meta, changeSet)
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if metaOut.AgentResolutionStatus != corerun.WorktreeAgentResolutionResolved || metaOut.MergeStatus != corerun.WorktreeMergeMerged {
					t.Fatalf("expected resolved metadata, got %#v", metaOut)
				}
			})
		})
	})

	t.Run("cleanup_worktree_covers_removal_and_keep_branches", func(t *testing.T) {
		provider := &scriptedWorktreeProvider{cleanupFn: func(context.Context, coreports.CleanupWorktreeRequest) (coreports.CleanupResult, error) {
			return coreports.CleanupResult{Removed: true}, nil
		}}
		e := &Executor{svc: Services{Worktrees: coreports.NewStaticWorktreeProviderRegistry(map[string]coreports.WorktreeProvider{"git": provider})}}
		state := newExecutionState("cleanup-1", plan, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), time.Now())
		state.worktreeProvider = "git"
		state.worktree = coreports.Worktree{ID: "wt-1", Name: "worktree-flow", Path: worktreeDir}
		meta := &corerun.WorktreeMetadata{}

		onSuccess := true
		state.plan.Workflow.Worktree.Cleanup.OnSuccess = &onSuccess
		e.cleanupWorktree(ctx, state, meta, corerun.RunSuccess)
		if meta.CleanupStatus != corerun.WorktreeCleanupRemoved {
			t.Fatalf("expected removed cleanup status, got %#v", meta)
		}

		meta = &corerun.WorktreeMetadata{MergeStatus: corerun.WorktreeMergeConflict}
		e.cleanupWorktree(ctx, state, meta, corerun.RunSuccess)
		if meta.CleanupStatus != corerun.WorktreeCleanupKept {
			t.Fatalf("expected kept conflict worktree, got %#v", meta)
		}

		state.plan.Workflow.Worktree.Cleanup.OnSuccess = nil
		state.plan.Workflow.Worktree.Cleanup.OnFailure = "cleanup"
		meta = &corerun.WorktreeMetadata{}
		e.cleanupWorktree(ctx, state, meta, corerun.RunFailed)
		if meta.CleanupStatus != corerun.WorktreeCleanupRemoved {
			t.Fatalf("expected failure cleanup removal, got %#v", meta)
		}

		meta = &corerun.WorktreeMetadata{}
		e.cleanupWorktree(ctx, state, meta, corerun.RunPaused)
		if meta.CleanupStatus != corerun.WorktreeCleanupKept {
			t.Fatalf("expected paused worktree to be kept, got %#v", meta)
		}
	})
}

func TestShouldCoverArtifactCopyBranches(t *testing.T) {
	ctx := context.Background()
	workingDir := t.TempDir()
	outsideDir := t.TempDir()
	insideDir := filepath.Join(workingDir, "inside")
	if err := os.MkdirAll(insideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	outsideLink := filepath.Join(workingDir, "linked")
	if err := os.Symlink(outsideDir, outsideLink); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workingDir, "report.txt"), []byte("secret-value"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outsideDir, "secret.txt"), []byte("secret-value"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(workingDir, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workingDir, "binary.bin"), []byte{0x00, 0x01, 0x02}, 0o644); err != nil {
		t.Fatal(err)
	}

	repo := newTestRunRepository(t.TempDir())
	executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
	state := newExecutionState("copy-1", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "copy-flow"}}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{"secret": "secret-value"}), time.Now())
	state.baseWorkingDir = workingDir

	t.Run("returns_empty_ref_when_source_missing", func(t *testing.T) {
		ref := executor.copyDeclaredArtifact(ctx, state, coreworkflow.NodeSpec{ID: "node"}, corerun.NodeResult{}, workingDir, coreworkflow.ArtifactSpec{Name: "missing", Path: "missing.txt"})
		if ref.ID != "" {
			t.Fatalf("expected missing source to be ignored, got %#v", ref)
		}
	})

	t.Run("returns_empty_ref_when_resolved_path_escapes_working_dir", func(t *testing.T) {
		ref := executor.copyDeclaredArtifact(ctx, state, coreworkflow.NodeSpec{ID: "node"}, corerun.NodeResult{}, workingDir, coreworkflow.ArtifactSpec{Name: "secret", Path: filepath.Join("linked", "secret.txt")})
		if ref.ID != "" {
			t.Fatalf("expected escaped path to be rejected, got %#v", ref)
		}
	})

	t.Run("returns_empty_ref_when_source_is_directory", func(t *testing.T) {
		ref := executor.copyDeclaredArtifact(ctx, state, coreworkflow.NodeSpec{ID: "node"}, corerun.NodeResult{}, workingDir, coreworkflow.ArtifactSpec{Name: "dir", Path: "dir"})
		if ref.ID != "" {
			t.Fatalf("expected directory source to be rejected, got %#v", ref)
		}
	})

	t.Run("masks_text_artifacts_and_preserves_binary_artifacts", func(t *testing.T) {
		ref := executor.copyDeclaredArtifact(ctx, state, coreworkflow.NodeSpec{ID: "node"}, corerun.NodeResult{InstanceID: "instance-1"}, workingDir, coreworkflow.ArtifactSpec{Name: "report", Path: "report.txt"})
		if ref.ID == "" || ref.MediaType != "text/plain" {
			t.Fatalf("expected text artifact ref, got %#v", ref)
		}
		if got := findArtifact(t, repo, "copy-1", "nodes/node/instance-1/artifacts/report"); !strings.Contains(string(got), "[REDACTED]") {
			t.Fatalf("expected masked artifact payload, got %s", string(got))
		}

		ref = executor.copyDeclaredArtifact(ctx, state, coreworkflow.NodeSpec{ID: "node"}, corerun.NodeResult{InstanceID: "instance-2"}, workingDir, coreworkflow.ArtifactSpec{Name: "binary", Path: "binary.bin", MediaType: "image/png"})
		if ref.ID == "" || ref.MediaType != "image/png" {
			t.Fatalf("expected binary artifact ref, got %#v", ref)
		}
		if got := findArtifact(t, repo, "copy-1", "nodes/node/instance-2/artifacts/binary"); string(got) != "\x00\x01\x02" {
			t.Fatalf("expected binary payload to remain unchanged, got %v", got)
		}
	})

	t.Run("returns_empty_ref_when_persistence_fails", func(t *testing.T) {
		repo.saveArtifactFn = func(context.Context, string, corerun.Artifact, []byte) error {
			return errors.New("save failed")
		}
		ref := executor.copyDeclaredArtifact(ctx, state, coreworkflow.NodeSpec{ID: "node"}, corerun.NodeResult{InstanceID: "instance-3"}, workingDir, coreworkflow.ArtifactSpec{Name: "report", Path: "report.txt"})
		if ref.ID != "" {
			t.Fatalf("expected save failure to return empty ref, got %#v", ref)
		}
	})
}

func TestShouldCoverHookBranches(t *testing.T) {
	ctx := context.Background()
	repo := newTestRunRepository(t.TempDir())
	events := &testEventSink{}
	executor := newTestExecutor(repo, events, &scriptedShellRunner{}, nil, nil)
	state := newExecutionState("hook-1", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "hook-flow"}}, map[string]any{"name": "agentflow"}, map[string]any{}, corerun.NewSecretMasker(map[string]any{"secret": "secret-value"}), time.Now())
	state.baseWorkingDir = t.TempDir()

	t.Run("returns_render_error_for_invalid_command", func(t *testing.T) {
		if err := executor.runHook(ctx, state, coreworkflow.HookSpec{Kind: "shell", Command: "${1+}"}, coreworkflow.HookPhaseBeforeRun, 0); err == nil || !strings.Contains(err.Error(), "render command") {
			t.Fatalf("expected command render error, got %v", err)
		}
	})

	t.Run("returns_render_error_for_invalid_env", func(t *testing.T) {
		if err := executor.runHook(ctx, state, coreworkflow.HookSpec{Kind: "shell", Command: "echo hi", Env: map[string]string{"BAD": "${1+}"}}, coreworkflow.HookPhaseBeforeRun, 0); err == nil || !strings.Contains(err.Error(), "render env.BAD") {
			t.Fatalf("expected env render error, got %v", err)
		}
	})

	t.Run("persists_artifacts_when_timeout_and_output_are_present", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{runFn: func(context.Context, coreports.ShellRequest) (coreports.ShellResult, error) {
			return coreports.ShellResult{Stdout: "out\n", Stderr: "err\n", ExitCode: 0}, nil
		}}, nil, nil)
		state := newExecutionState("hook-2", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "hook-flow"}}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), time.Now())
		state.baseWorkingDir = t.TempDir()
		if err := executor.runHook(context.Background(), state, coreworkflow.HookSpec{Kind: "shell", Command: "echo hi", Timeout: 1, Env: map[string]string{"NAME": "${inputs.name}"}}, coreworkflow.HookPhaseAfterRun, 1); err != nil {
			t.Fatalf("expected hook success, got %v", err)
		}
		if len(repo.savedArtifacts) < 3 {
			t.Fatalf("expected hook stdout/stderr/result artifacts, got %#v", repo.savedArtifacts)
		}
	})

	t.Run("emits_artifact_failure_events_when_stdout_or_stderr_cannot_be_saved", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		repo.saveArtifactFn = func(context.Context, string, corerun.Artifact, []byte) error {
			return errors.New("artifact failed")
		}
		executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{runFn: func(context.Context, coreports.ShellRequest) (coreports.ShellResult, error) {
			return coreports.ShellResult{Stdout: "out\n", Stderr: "err\n", ExitCode: 0}, nil
		}}, nil, nil)
		state := newExecutionState("hook-3", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "hook-flow"}}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), time.Now())
		state.baseWorkingDir = t.TempDir()
		if err := executor.runHook(context.Background(), state, coreworkflow.HookSpec{Kind: "shell", Command: "echo hi"}, coreworkflow.HookPhaseAfterRun, 2); err != nil {
			t.Fatalf("expected hook success despite artifact failures, got %v", err)
		}
	})

	t.Run("save_hook_artifact_handles_blank_content_and_persistence_failures", func(t *testing.T) {
		if err := executor.saveHookArtifact(ctx, state, "hooks/before_run/000", "stdout.txt", "   "); err != nil {
			t.Fatalf("expected blank content to be ignored, got %v", err)
		}
		repo.saveArtifactFn = func(context.Context, string, corerun.Artifact, []byte) error {
			return errors.New("save failed")
		}
		if err := executor.saveHookArtifact(ctx, state, "hooks/before_run/000", "stderr.txt", "secret-value"); err == nil || !strings.Contains(err.Error(), "save failed") {
			t.Fatalf("expected save failure, got %v", err)
		}
	})
}
