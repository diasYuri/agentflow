package workflow

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestImportSpecUnmarshalYAMLBranches(t *testing.T) {
	t.Run("nil node is ignored", func(t *testing.T) {
		var spec ImportSpec
		if err := spec.UnmarshalYAML(nil); err != nil {
			t.Fatalf("expected nil node to be ignored, got %v", err)
		}
	})

	t.Run("scalar node trims whitespace", func(t *testing.T) {
		var spec ImportSpec
		node := &yaml.Node{Kind: yaml.ScalarNode, Value: "  workflows/step.yaml  "}
		if err := spec.UnmarshalYAML(node); err != nil {
			t.Fatalf("expected scalar import to decode, got %v", err)
		}
		if spec.Path != "workflows/step.yaml" {
			t.Fatalf("expected trimmed path, got %q", spec.Path)
		}
	})

	t.Run("mapping node decodes structure", func(t *testing.T) {
		var spec ImportSpec
		node := &yaml.Node{
			Kind: yaml.MappingNode,
			Content: []*yaml.Node{
				{Kind: yaml.ScalarNode, Value: "path"},
				{Kind: yaml.ScalarNode, Value: "workflows/other.yaml"},
			},
		}
		if err := spec.UnmarshalYAML(node); err != nil {
			t.Fatalf("expected mapping import to decode, got %v", err)
		}
		if spec.Path != "workflows/other.yaml" {
			t.Fatalf("expected decoded path, got %q", spec.Path)
		}
	})

	t.Run("mapping decode errors are returned", func(t *testing.T) {
		var spec ImportSpec
		node := &yaml.Node{
			Kind: yaml.MappingNode,
			Content: []*yaml.Node{
				{Kind: yaml.ScalarNode, Value: "path"},
				{Kind: yaml.SequenceNode},
			},
		}
		err := spec.UnmarshalYAML(node)
		if err == nil {
			t.Fatal("expected error")
		}
	})

	t.Run("invalid node kinds are rejected", func(t *testing.T) {
		var spec ImportSpec
		err := spec.UnmarshalYAML(&yaml.Node{Kind: yaml.SequenceNode})
		if err == nil {
			t.Fatal("expected error")
		}
		if !strings.Contains(err.Error(), "import must be a string or mapping") {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}

func TestWorkflowSpecNodeByIDBranches(t *testing.T) {
	spec := WorkflowSpec{
		Nodes: []NodeSpec{
			{ID: "first", Kind: NodeKindNoop},
			{ID: "second", Kind: NodeKindNoop},
		},
	}

	node, ok := spec.NodeByID("second")
	if !ok {
		t.Fatal("expected node to be found")
	}
	if node.ID != "second" {
		t.Fatalf("expected second node, got %q", node.ID)
	}

	if _, ok := spec.NodeByID("missing"); ok {
		t.Fatal("expected missing node lookup to fail")
	}
}

func TestApplyWorktreeDefaultsBranches(t *testing.T) {
	t.Run("disabled worktree is left untouched", func(t *testing.T) {
		spec := &WorkflowSpec{
			Worktree: WorktreeSpec{
				Enabled:  false,
				Provider: "custom",
				Base:     "other",
				Merge:    WorktreeMergeSpec{Strategy: "manual", OnConflict: "stop"},
				Cleanup:  WorktreeCleanupSpec{OnSuccess: ptr(false), OnFailure: "delete"},
			},
		}

		ApplyWorktreeDefaults(spec)

		if spec.Worktree.Provider != "custom" || spec.Worktree.Base != "other" {
			t.Fatalf("expected disabled worktree to remain unchanged, got %+v", spec.Worktree)
		}
		if spec.Worktree.Merge.Strategy != "manual" || spec.Worktree.Merge.OnConflict != "stop" {
			t.Fatalf("expected disabled worktree merge to remain unchanged, got %+v", spec.Worktree.Merge)
		}
		if spec.Worktree.Cleanup.OnFailure != "delete" || spec.Worktree.Cleanup.OnSuccess == nil || *spec.Worktree.Cleanup.OnSuccess {
			t.Fatalf("expected disabled worktree cleanup to remain unchanged, got %+v", spec.Worktree.Cleanup)
		}
	})

	t.Run("enabled worktree fills missing defaults", func(t *testing.T) {
		spec := &WorkflowSpec{
			Worktree: WorktreeSpec{
				Enabled: true,
			},
		}

		ApplyWorktreeDefaults(spec)

		if spec.Worktree.Provider != "codex" {
			t.Fatalf("expected default provider, got %q", spec.Worktree.Provider)
		}
		if spec.Worktree.Base != "current" {
			t.Fatalf("expected default base, got %q", spec.Worktree.Base)
		}
		if spec.Worktree.Merge.Strategy != "deterministic" {
			t.Fatalf("expected default merge strategy, got %q", spec.Worktree.Merge.Strategy)
		}
		if spec.Worktree.Merge.OnConflict != "agent" {
			t.Fatalf("expected default merge conflict mode, got %q", spec.Worktree.Merge.OnConflict)
		}
		if spec.Worktree.Cleanup.OnFailure != "keep" {
			t.Fatalf("expected default cleanup policy, got %q", spec.Worktree.Cleanup.OnFailure)
		}
		if spec.Worktree.Cleanup.OnSuccess == nil || !*spec.Worktree.Cleanup.OnSuccess {
			t.Fatal("expected default cleanup success flag to be true")
		}
	})

	t.Run("enabled worktree preserves explicit values", func(t *testing.T) {
		spec := &WorkflowSpec{
			Worktree: WorktreeSpec{
				Enabled:  true,
				Provider: "claude",
				Base:     "current",
				Merge:    WorktreeMergeSpec{Strategy: "deterministic", OnConflict: "agent"},
				Cleanup:  WorktreeCleanupSpec{OnSuccess: ptr(false), OnFailure: "cleanup"},
			},
		}

		ApplyWorktreeDefaults(spec)

		if spec.Worktree.Provider != "claude" {
			t.Fatalf("expected explicit provider to be preserved, got %q", spec.Worktree.Provider)
		}
		if spec.Worktree.Base != "current" {
			t.Fatalf("expected explicit base to be preserved, got %q", spec.Worktree.Base)
		}
		if spec.Worktree.Merge.Strategy != "deterministic" || spec.Worktree.Merge.OnConflict != "agent" {
			t.Fatalf("expected explicit merge settings to be preserved, got %+v", spec.Worktree.Merge)
		}
		if spec.Worktree.Cleanup.OnFailure != "cleanup" || spec.Worktree.Cleanup.OnSuccess == nil || *spec.Worktree.Cleanup.OnSuccess {
			t.Fatalf("expected explicit cleanup settings to be preserved, got %+v", spec.Worktree.Cleanup)
		}
	})
}
