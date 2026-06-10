package yaml

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/diasYuri/agentflow/internal/core/workflow"
)

func TestWorkflowRepositoryLoadRejectsBlankNameAndDirectPathErrors(t *testing.T) {
	repo := NewWorkflowRepository(t.TempDir(), t.TempDir())

	_, _, err := repo.Load(context.Background(), "   ")
	if err == nil {
		t.Fatal("expected blank workflow name to fail")
	}
	if !strings.Contains(err.Error(), "workflow name is required") {
		t.Fatalf("unexpected error: %v", err)
	}

	root := t.TempDir()
	path := filepath.Join(root, "broken.yaml")
	if err := os.WriteFile(path, []byte("version: \"1\"\nname: broken\nnodes:\n  - id: ok\n    kind: noop\nworktree: [\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, _, err = repo.Load(context.Background(), path)
	if err == nil {
		t.Fatal("expected malformed direct workflow path to fail")
	}
	if !strings.Contains(err.Error(), "decode workflow yaml:") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestWorkflowRepositoryLoadWrapsScopeErrors(t *testing.T) {
	t.Run("local", func(t *testing.T) {
		localRoot := t.TempDir()
		_ = writeWorkflowFile(t, localRoot, "local.yaml", "local-workflow", "local")

		repo := NewWorkflowRepository(localRoot, filepath.Join(t.TempDir(), "global"))
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		_, _, err := repo.Load(ctx, "local-workflow")
		if err == nil {
			t.Fatal("expected local scope scan to fail")
		}
		if !strings.Contains(err.Error(), "local workflows: context canceled") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("global", func(t *testing.T) {
		globalRoot := t.TempDir()
		_ = writeWorkflowFile(t, globalRoot, "global.yaml", "global-workflow", "global")

		repo := NewWorkflowRepository(filepath.Join(t.TempDir(), "missing-local"), globalRoot)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		_, _, err := repo.Load(ctx, "global-workflow")
		if err == nil {
			t.Fatal("expected global scope scan to fail")
		}
		if !strings.Contains(err.Error(), "global workflows: context canceled") {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}

func TestFindInScopeCoversDirectoryScanningBranches(t *testing.T) {
	t.Run("empty root", func(t *testing.T) {
		repo := NewWorkflowRepository()
		spec, path, errs, err := repo.findInScope(context.Background(), "", "target")
		if spec != nil || path != "" || len(errs) != 0 || err != nil {
			t.Fatalf("expected empty root to short-circuit, got spec=%#v path=%q errs=%v err=%v", spec, path, errs, err)
		}
	})

	t.Run("missing root", func(t *testing.T) {
		repo := NewWorkflowRepository()
		spec, path, errs, err := repo.findInScope(context.Background(), filepath.Join(t.TempDir(), "missing"), "target")
		if spec != nil || path != "" || len(errs) != 0 || err != nil {
			t.Fatalf("expected missing root to short-circuit, got spec=%#v path=%q errs=%v err=%v", spec, path, errs, err)
		}
	})

	t.Run("read dir error", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "root-file.yaml")
		if err := os.WriteFile(root, []byte("not a directory"), 0o644); err != nil {
			t.Fatal(err)
		}

		repo := NewWorkflowRepository()
		spec, path, errs, err := repo.findInScope(context.Background(), root, "target")
		if spec != nil || path != "" || err != nil {
			t.Fatalf("expected read dir error to stay in scanErrs, got spec=%#v path=%q err=%v", spec, path, err)
		}
		if len(errs) != 1 || !strings.Contains(errs[0].Error(), root) {
			t.Fatalf("unexpected scan errors: %v", errs)
		}
	})

	t.Run("scans entries and returns the unique match", func(t *testing.T) {
		root := t.TempDir()
		if err := os.Mkdir(filepath.Join(root, "subdir"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "ignored.txt"), []byte("ignore"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "broken.yaml"), []byte("version: \"1\"\nname: broken\nnodes:\n  - id: ok\n    kind: noop\nworktree: [\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "other.yaml"), []byte("version: \"1\"\nname: other\nnodes:\n  - id: ok\n    kind: noop\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		matchPath := writeWorkflowFile(t, root, "match.yml", "target", "match")

		repo := NewWorkflowRepository()
		spec, path, errs, err := repo.findInScope(context.Background(), root, "target")
		if err != nil {
			t.Fatal(err)
		}
		if spec == nil {
			t.Fatal("expected a matching workflow")
		}
		if spec.Name != "target" {
			t.Fatalf("expected target workflow, got %q", spec.Name)
		}
		if path != matchPath {
			t.Fatalf("expected match path %q, got %q", matchPath, path)
		}
		if len(errs) != 1 || !strings.Contains(errs[0].Error(), "broken.yaml") {
			t.Fatalf("expected one decode error for broken.yaml, got %v", errs)
		}
	})

	t.Run("canceled context", func(t *testing.T) {
		root := t.TempDir()
		_ = writeWorkflowFile(t, root, "target.yaml", "target", "target")

		repo := NewWorkflowRepository()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		spec, path, errs, err := repo.findInScope(ctx, root, "target")
		if spec != nil || path != "" {
			t.Fatalf("expected no match on canceled context, got spec=%#v path=%q", spec, path)
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context canceled error, got %v", err)
		}
		if len(errs) != 0 {
			t.Fatalf("expected no scan errors on immediate cancel, got %v", errs)
		}
	})
}

func TestIsWorkflowPathCoversAllDecisionBranches(t *testing.T) {
	tempDir := t.TempDir()
	originalWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chdir(originalWD)
	})
	if err := os.Chdir(tempDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tempDir, "present.yml"), []byte("version: \"1\"\nname: present\nnodes:\n  - id: ok\n    kind: noop\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		ref  string
		want bool
	}{
		{name: "missing extension", ref: "workflow.txt", want: false},
		{name: "path with separator", ref: filepath.Join("sub", "workflow.yaml"), want: true},
		{name: "absolute path", ref: filepath.Join(tempDir, "absolute.json"), want: true},
		{name: "relative existing file", ref: "present.yml", want: true},
		{name: "relative missing file", ref: "missing.yml", want: false},
		{name: "empty", ref: "", want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isWorkflowPath(tc.ref); got != tc.want {
				t.Fatalf("isWorkflowPath(%q) = %v, want %v", tc.ref, got, tc.want)
			}
		})
	}
}

func TestDecodeWorkflowAndWrapperHandleErrors(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		root := t.TempDir()
		path := writeWorkflowFile(t, root, "valid.yaml", "valid", "valid")

		spec, err := DecodeWorkflow(path)
		if err != nil {
			t.Fatal(err)
		}
		if spec.Name != "valid" {
			t.Fatalf("expected valid workflow, got %q", spec.Name)
		}
	})

	t.Run("missing file", func(t *testing.T) {
		_, err := DecodeWorkflow(filepath.Join(t.TempDir(), "missing.yaml"))
		if err == nil {
			t.Fatal("expected missing file to fail")
		}
		if !strings.Contains(err.Error(), "no such file") && !strings.Contains(err.Error(), "open ") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("expand macros error", func(t *testing.T) {
		root := t.TempDir()
		path := filepath.Join(root, "broken-step.yaml")
		content := []byte(`version: "2"
name: broken-step
nodes:
  - id: run
    ref: missing-step
`)
		if err := os.WriteFile(path, content, 0o644); err != nil {
			t.Fatal(err)
		}

		_, err := DecodeWorkflow(path)
		if err == nil {
			t.Fatal("expected unknown step to fail")
		}
		if !strings.Contains(err.Error(), "expand macros: unknown step \"missing-step\"") {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}

func TestResolveImportsWrapsNestedMergeConflicts(t *testing.T) {
	root := t.TempDir()
	basePath := filepath.Join(root, "base.yaml")
	otherPath := filepath.Join(root, "other.yaml")
	mainPath := filepath.Join(root, "main.yaml")

	if err := os.WriteFile(basePath, []byte(`version: "2"
name: base
nodes:
  - id: shared
    kind: noop
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(otherPath, []byte(`version: "2"
name: other
nodes:
  - id: shared
    kind: noop
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mainPath, []byte(`version: "2"
name: main
imports:
  - path: base.yaml
  - path: other.yaml
nodes:
  - id: local
    kind: noop
`), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := decodeWorkflow(mainPath)
	if err == nil {
		t.Fatal("expected nested import conflict")
	}
	if !strings.Contains(err.Error(), `import "other.yaml": node id conflict after merge: "shared"`) {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestMergeSpecsPrecedenceAndConflicts(t *testing.T) {
	t.Run("overlay precedence", func(t *testing.T) {
		baseFailFast := false
		overlayFailFast := true

		base := workflow.WorkflowSpec{
			Version:     workflow.WorkflowVersion1,
			Name:        "base",
			Description: "base-desc",
			Inputs: map[string]workflow.InputSpec{
				"shared":   {Type: "base"},
				"baseOnly": {Type: "base-only"},
			},
			Vars: map[string]any{
				"shared":   "base",
				"baseOnly": 1,
			},
			Secrets: map[string]workflow.SecretSpec{
				"shared":   {Env: "BASE_SHARED"},
				"baseOnly": {Env: "BASE_ONLY"},
			},
			Defaults: workflow.DefaultsSpec{
				Timeout:    3,
				Retries:    1,
				WorkingDir: "base-dir",
			},
			Execution: workflow.ExecutionSpec{
				MaxConcurrency:     2,
				FailFast:           &baseFailFast,
				OutputDir:          "base-out",
				MaxNodeOutputBytes: 8,
			},
			Nodes: []workflow.NodeSpec{{ID: "base-node", Kind: workflow.NodeKindNoop}},
			Worktree: workflow.WorktreeSpec{
				Enabled:  false,
				Provider: "base",
			},
			Outputs: map[string]workflow.OutputSpec{
				"shared":   {Type: "base"},
				"baseOnly": {Type: "base"},
			},
			Hooks: []workflow.HookSpec{{Kind: "base"}},
			Steps: map[string]workflow.ReusableStepSpec{
				"base-step": {Nodes: []workflow.NodeSpec{{ID: "base-step-node", Kind: workflow.NodeKindNoop}}},
			},
		}

		overlay := workflow.WorkflowSpec{
			Version:     workflow.WorkflowVersion2,
			Name:        "overlay",
			Description: "overlay-desc",
			Inputs: map[string]workflow.InputSpec{
				"shared":      {Type: "overlay"},
				"overlayOnly": {Type: "overlay-only"},
			},
			Vars: map[string]any{
				"shared":      "overlay",
				"overlayOnly": 2,
			},
			Secrets: map[string]workflow.SecretSpec{
				"shared":      {Env: "OVERLAY_SHARED"},
				"overlayOnly": {Env: "OVERLAY_ONLY"},
			},
			Defaults: workflow.DefaultsSpec{
				Timeout:    11,
				Retries:    4,
				WorkingDir: "overlay-dir",
			},
			Execution: workflow.ExecutionSpec{
				MaxConcurrency:     9,
				FailFast:           &overlayFailFast,
				PauseWhenFail:      true,
				OutputDir:          "overlay-out",
				MaxNodeOutputBytes: 42,
			},
			Nodes: []workflow.NodeSpec{{ID: "overlay-node", Kind: workflow.NodeKindNoop}},
			Worktree: workflow.WorktreeSpec{
				Enabled:  true,
				Provider: "overlay",
				Base:     "current",
			},
			Outputs: map[string]workflow.OutputSpec{
				"shared":      {Type: "overlay"},
				"overlayOnly": {Type: "overlay"},
			},
			Hooks: []workflow.HookSpec{{Kind: "overlay"}},
			Steps: map[string]workflow.ReusableStepSpec{
				"overlay-step": {Nodes: []workflow.NodeSpec{{ID: "overlay-step-node", Kind: workflow.NodeKindNoop}}},
			},
		}

		merged, err := mergeSpecs(base, overlay)
		if err != nil {
			t.Fatal(err)
		}
		if merged.Version != overlay.Version || merged.Name != overlay.Name || merged.Description != overlay.Description {
			t.Fatalf("expected overlay metadata to win, got %#v", merged)
		}
		if got := merged.Inputs["shared"].Type; got != "overlay" {
			t.Fatalf("expected overlay input to win, got %q", got)
		}
		if got := merged.Inputs["baseOnly"].Type; got != "base-only" {
			t.Fatalf("expected base-only input to remain, got %q", got)
		}
		if got := merged.Vars["shared"]; got != "overlay" {
			t.Fatalf("expected overlay var to win, got %#v", got)
		}
		if got := merged.Secrets["shared"].Env; got != "OVERLAY_SHARED" {
			t.Fatalf("expected overlay secret to win, got %q", got)
		}
		if merged.Defaults.Timeout != overlay.Defaults.Timeout || merged.Defaults.Retries != overlay.Defaults.Retries || merged.Defaults.WorkingDir != overlay.Defaults.WorkingDir {
			t.Fatalf("expected overlay defaults to win, got %#v", merged.Defaults)
		}
		if merged.Execution.MaxConcurrency != overlay.Execution.MaxConcurrency {
			t.Fatalf("expected overlay max concurrency, got %d", merged.Execution.MaxConcurrency)
		}
		if merged.Execution.FailFast == nil || *merged.Execution.FailFast != overlayFailFast {
			t.Fatalf("expected overlay fail_fast pointer, got %#v", merged.Execution.FailFast)
		}
		if !merged.Execution.PauseWhenFail {
			t.Fatal("expected pause_when_fail to be preserved")
		}
		if merged.Execution.OutputDir != overlay.Execution.OutputDir || merged.Execution.MaxNodeOutputBytes != overlay.Execution.MaxNodeOutputBytes {
			t.Fatalf("expected overlay execution settings, got %#v", merged.Execution)
		}
		if merged.Worktree != overlay.Worktree {
			t.Fatalf("expected overlay worktree to win, got %#v", merged.Worktree)
		}
		if len(merged.Outputs) != 3 || merged.Outputs["shared"].Type != "overlay" {
			t.Fatalf("expected merged outputs to prefer overlay, got %#v", merged.Outputs)
		}
		if len(merged.Hooks) != 2 || merged.Hooks[0].Kind != "base" || merged.Hooks[1].Kind != "overlay" {
			t.Fatalf("expected hooks to append in order, got %#v", merged.Hooks)
		}
		if len(merged.Steps) != 2 {
			t.Fatalf("expected merged steps, got %#v", merged.Steps)
		}
		if len(merged.Nodes) != 2 || merged.Nodes[0].ID != "base-node" || merged.Nodes[1].ID != "overlay-node" {
			t.Fatalf("expected nodes to append in order, got %#v", merged.Nodes)
		}
	})

	t.Run("step conflict", func(t *testing.T) {
		base := workflow.WorkflowSpec{
			Steps: map[string]workflow.ReusableStepSpec{
				"conflict": {Nodes: []workflow.NodeSpec{{ID: "base", Kind: workflow.NodeKindNoop}}},
			},
		}
		overlay := workflow.WorkflowSpec{
			Steps: map[string]workflow.ReusableStepSpec{
				"conflict": {Nodes: []workflow.NodeSpec{{ID: "overlay", Kind: workflow.NodeKindNoop}}},
			},
		}

		_, err := mergeSpecs(base, overlay)
		if err == nil {
			t.Fatal("expected step conflict")
		}
		if !strings.Contains(err.Error(), `step name conflict: "conflict"`) {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("node conflict", func(t *testing.T) {
		base := workflow.WorkflowSpec{
			Nodes: []workflow.NodeSpec{{ID: "shared", Kind: workflow.NodeKindNoop}},
		}
		overlay := workflow.WorkflowSpec{
			Nodes: []workflow.NodeSpec{{ID: "shared", Kind: workflow.NodeKindBash}},
		}

		_, err := mergeSpecs(base, overlay)
		if err == nil {
			t.Fatal("expected node conflict")
		}
		if !strings.Contains(err.Error(), `node id conflict after merge: "shared"`) {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}

func TestNormalizeWorktreeHandlesEdgeCases(t *testing.T) {
	t.Run("no worktree configured", func(t *testing.T) {
		spec := workflow.WorkflowSpec{}
		if err := normalizeWorktree(&spec, yaml.Node{}, ""); err != nil {
			t.Fatal(err)
		}
		if spec.Worktree != (workflow.WorktreeSpec{}) {
			t.Fatalf("expected worktree to remain empty, got %#v", spec.Worktree)
		}
	})

	t.Run("provider shortcut applies defaults", func(t *testing.T) {
		spec := workflow.WorkflowSpec{}
		if err := normalizeWorktree(&spec, yaml.Node{}, "pi"); err != nil {
			t.Fatal(err)
		}
		if !spec.Worktree.Enabled {
			t.Fatal("expected worktree to be enabled")
		}
		if spec.Worktree.Provider != "pi" {
			t.Fatalf("expected provider pi, got %q", spec.Worktree.Provider)
		}
		if spec.Worktree.Base != "current" || spec.Worktree.Merge.Strategy != "deterministic" || spec.Worktree.Merge.OnConflict != "agent" || spec.Worktree.Cleanup.OnFailure != "keep" || spec.Worktree.Cleanup.OnSuccess == nil || !*spec.Worktree.Cleanup.OnSuccess {
			t.Fatalf("expected worktree defaults, got %#v", spec.Worktree)
		}
	})

	t.Run("rejects invalid scalar value", func(t *testing.T) {
		spec := workflow.WorkflowSpec{}
		err := normalizeWorktree(&spec, yaml.Node{Kind: yaml.ScalarNode, Value: "not-a-bool"}, "")
		if err == nil {
			t.Fatal("expected invalid scalar to fail")
		}
		if !strings.Contains(err.Error(), "worktree:") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("rejects invalid mapping value", func(t *testing.T) {
		var raw struct {
			Worktree yaml.Node `yaml:"worktree"`
		}
		if err := yaml.Unmarshal([]byte("worktree:\n  enabled: maybe\n"), &raw); err != nil {
			t.Fatal(err)
		}

		spec := workflow.WorkflowSpec{}
		err := normalizeWorktree(&spec, raw.Worktree, "")
		if err == nil {
			t.Fatal("expected invalid mapping to fail")
		}
		if !strings.Contains(err.Error(), "worktree:") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("rejects unsupported kind", func(t *testing.T) {
		spec := workflow.WorkflowSpec{}
		err := normalizeWorktree(&spec, yaml.Node{Kind: yaml.SequenceNode}, "")
		if err == nil {
			t.Fatal("expected unsupported kind to fail")
		}
		if !strings.Contains(err.Error(), "worktree: must be boolean or object") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("rejects provider conflicts", func(t *testing.T) {
		var raw struct {
			Worktree yaml.Node `yaml:"worktree"`
		}
		if err := yaml.Unmarshal([]byte("worktree:\n  enabled: true\n  provider: codex\n"), &raw); err != nil {
			t.Fatal(err)
		}

		spec := workflow.WorkflowSpec{}
		err := normalizeWorktree(&spec, raw.Worktree, "pi")
		if err == nil {
			t.Fatal("expected provider conflict to fail")
		}
		if !strings.Contains(err.Error(), `worktree.provider "codex" conflicts with worktree-provider "pi"`) {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}
