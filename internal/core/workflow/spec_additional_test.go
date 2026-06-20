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

// TestWorkflowSpecYAMLV2FieldsOmitempty is a regression test
// for the goal-flow bug where a v1 spec with a nil-but-marshal-
// preserved `imports` (or any other v2-only field) round-tripped
// through MarshalYAML → yaml.Unmarshal as a non-nil empty slice
// and tripped the v1 validator at use-case load time. The YAML
// tags now use `omitempty`, so a v1 spec with no v2 fields
// produces a YAML document that does not mention them at the
// top level.
func TestWorkflowSpecYAMLV2FieldsOmitempty(t *testing.T) {
	spec := &WorkflowSpec{
		Version: WorkflowVersion1,
		Name:    "v1-only",
		Nodes:   []NodeSpec{{ID: "ok", Kind: NodeKindNoop}},
	}
	out, err := MarshalYAML(spec)
	if err != nil {
		t.Fatalf("MarshalYAML: %v", err)
	}

	// The top-level WorkflowSpec v2-only fields must be
	// absent from the YAML. They sit at column 0 of the
	// document; the NodeSpec's own `outputs:` is nested
	// under each node and is allowed.
	for _, banned := range []string{"imports:", "hooks:", "steps:"} {
		if strings.Contains(out, "\n"+banned) {
			t.Errorf("YAML output for v1-only spec must not contain top-level %q\n---\n%s\n---", banned, out)
		}
	}
	// Top-level `outputs:` is also banned. To distinguish it
	// from NodeSpec.Outputs, look for the field at column 0
	// only. yaml.v3 emits top-level scalar keys with no
	// indent, and the NodeSpec field appears under the
	// `nodes:` list with 4-space indent.
	if hasTopLevelKey(out, "outputs:") {
		t.Errorf("YAML output for v1-only spec must not contain top-level %q\n---\n%s\n---", "outputs:", out)
	}

	// Round-trip through the same yaml library the loader uses
	// and confirm the v2 fields stay nil.
	var roundtripped WorkflowSpec
	if err := yaml.Unmarshal([]byte(out), &roundtripped); err != nil {
		t.Fatalf("yaml.Unmarshal: %v", err)
	}
	if roundtripped.Imports != nil {
		t.Errorf("Imports = %#v, want nil after round-trip", roundtripped.Imports)
	}
	if roundtripped.Outputs != nil {
		t.Errorf("Outputs = %#v, want nil after round-trip", roundtripped.Outputs)
	}
	if roundtripped.Hooks != nil {
		t.Errorf("Hooks = %#v, want nil after round-trip", roundtripped.Hooks)
	}
	if roundtripped.Steps != nil {
		t.Errorf("Steps = %#v, want nil after round-trip", roundtripped.Steps)
	}
}

// hasTopLevelKey reports whether key appears at column 0 in
// yaml. The yaml.v3 emitter indents nested keys with spaces;
// top-level keys always start at column 0.
func hasTopLevelKey(yamlText, key string) bool {
	for _, line := range strings.Split(yamlText, "\n") {
		if strings.HasPrefix(line, key) {
			return true
		}
	}
	return false
}

// TestNodeSpecYAMLV2FieldsOmitempty is a regression test for the
// "node params are not supported in workflow version \"1\"" bug
// that surfaced when the goal generator emitted a v1 spec. The
// NodeSpec v2-only fields (Ref, Params, Outputs) had
// `json:",omitempty"` but their YAML tag lacked `,omitempty`, so
// MarshalYAML wrote `params: {}` / `outputs: {}` to disk even when
// the in-memory values were nil. The use-case re-loaded the YAML,
// got back non-nil empty maps, and Validate rejected the spec at
// launch time — too late for the goal-side validator to catch.
//
// This test asserts that:
//
//  1. MarshalYAML of a v1 spec with nil v2-only node fields does
//     NOT emit those keys under any node (the YAML emitter
//     respects the `,omitempty` tag).
//  2. A v1 spec round-tripped through MarshalYAML → yaml.Unmarshal
//     still passes Validate — i.e. the loader does not reintroduce
//     the v2 fields as non-nil empty collections.
func TestNodeSpecYAMLV2FieldsOmitempty(t *testing.T) {
	spec := &WorkflowSpec{
		Version: WorkflowVersion1,
		Name:    "v1-only-nodes",
		Nodes: []NodeSpec{
			{ID: "n1", Kind: NodeKindAgent, Prompt: "do it"},
		},
	}
	out, err := MarshalYAML(spec)
	if err != nil {
		t.Fatalf("MarshalYAML: %v", err)
	}
	// The node-level v2-only fields must be absent. They sit
	// nested under each node in the `nodes:` list with 6-space
	// indent (yaml.v3 emitter convention). A bare `params:`
	// substring would also catch legitimate `output_schema:`
	// etc, so we look for the field at 6-space indent.
	for _, banned := range []string{"params:", "outputs:", "ref:"} {
		if strings.Contains(out, "\n      "+banned) {
			t.Errorf("YAML output for v1-only spec must not contain node-level %q\n---\n%s\n---", banned, out)
		}
	}

	// Round-trip and validate: the v1 validator's
	// validateV1WorkflowScope must not flag the round-tripped
	// spec. Before the fix it would error with "node params are
	// not supported in workflow version \"1\"".
	var roundtripped WorkflowSpec
	if err := yaml.Unmarshal([]byte(out), &roundtripped); err != nil {
		t.Fatalf("yaml.Unmarshal: %v", err)
	}
	if err := Validate(&roundtripped, nil, nil); err != nil {
		t.Fatalf("Validate after round-trip failed: %v", err)
	}
	if roundtripped.Nodes[0].Params != nil {
		t.Errorf("roundtripped node.Params = %#v, want nil", roundtripped.Nodes[0].Params)
	}
	if roundtripped.Nodes[0].Outputs != nil {
		t.Errorf("roundtripped node.Outputs = %#v, want nil", roundtripped.Nodes[0].Outputs)
	}
}
