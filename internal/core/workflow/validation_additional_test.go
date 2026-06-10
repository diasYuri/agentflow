package workflow

import (
	"reflect"
	"strings"
	"testing"
)

type intAlias int
type floatAlias float64
type uintAlias uint

func expectErrorContains(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error containing %q", want)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("expected error containing %q, got %v", want, err)
	}
}

func TestShouldRejectIncompleteWorkflowMetadataWhenRequiredFieldsAreMissing(t *testing.T) {
	t.Run("nil spec", func(t *testing.T) {
		expectErrorContains(t, Validate(nil, nil, nil), "workflow is nil")
	})

	t.Run("missing name", func(t *testing.T) {
		spec := &WorkflowSpec{
			Version: WorkflowVersion1,
			Nodes:   []NodeSpec{{ID: "start", Kind: NodeKindNoop}},
		}
		expectErrorContains(t, Validate(spec, DefaultProviders(), nil), "workflow name is required")
	})

	t.Run("missing nodes", func(t *testing.T) {
		spec := &WorkflowSpec{
			Version: WorkflowVersion1,
			Name:    "no-nodes",
		}
		expectErrorContains(t, Validate(spec, DefaultProviders(), nil), "workflow must define at least one node")
	})
}

func TestShouldValidateWorktreeBranchesWhenProviderLookupIsOptional(t *testing.T) {
	t.Run("disabled worktree bypasses validation", func(t *testing.T) {
		err := validateWorktree(WorktreeSpec{
			Enabled:  false,
			Provider: "unknown",
			Base:     "invalid",
			Merge:    WorktreeMergeSpec{Strategy: "invalid", OnConflict: "invalid"},
			Cleanup:  WorktreeCleanupSpec{OnFailure: "invalid"},
		}, nil)
		if err != nil {
			t.Fatalf("expected disabled worktree to skip validation, got %v", err)
		}
	})

	t.Run("nil provider registry still accepts built-in providers", func(t *testing.T) {
		err := validateWorktree(WorktreeSpec{
			Enabled:  true,
			Provider: "codex",
			Base:     "current",
			Merge:    WorktreeMergeSpec{Strategy: "deterministic", OnConflict: "agent"},
			Cleanup:  WorktreeCleanupSpec{OnSuccess: ptr(true), OnFailure: "keep"},
		}, nil)
		if err != nil {
			t.Fatalf("expected built-in provider to validate without registry, got %v", err)
		}
	})

	t.Run("nil provider registry rejects unknown provider", func(t *testing.T) {
		err := validateWorktree(WorktreeSpec{
			Enabled:  true,
			Provider: "unknown",
			Base:     "current",
			Merge:    WorktreeMergeSpec{Strategy: "deterministic", OnConflict: "agent"},
			Cleanup:  WorktreeCleanupSpec{OnSuccess: ptr(true), OnFailure: "keep"},
		}, nil)
		expectErrorContains(t, err, `unknown worktree agent provider "unknown"`)
	})
}

func TestShouldValidateInputSpecsBranches(t *testing.T) {
	t.Run("empty name", func(t *testing.T) {
		err := validateInputSpecs(map[string]InputSpec{
			"": {Type: "string"},
		}, WorkflowVersion2)
		expectErrorContains(t, err, "inputs must not contain an empty name")
	})

	t.Run("unsupported type without schema", func(t *testing.T) {
		err := validateInputSpecs(map[string]InputSpec{
			"count": {Type: "duration"},
		}, WorkflowVersion2)
		expectErrorContains(t, err, `input "count" type must be one of`)
	})

	t.Run("schema type conflict", func(t *testing.T) {
		err := validateInputSpecs(map[string]InputSpec{
			"count": {
				Type: "string",
				Schema: map[string]any{
					"type": "integer",
				},
			},
		}, WorkflowVersion2)
		expectErrorContains(t, err, `input "count": type "string" conflicts with schema.type "integer"`)
	})

	t.Run("schema unsupported in v1", func(t *testing.T) {
		err := validateInputSpecs(map[string]InputSpec{
			"config": {
				Schema: map[string]any{
					"type": "object",
				},
			},
		}, WorkflowVersion1)
		expectErrorContains(t, err, `inputs.config.schema is not supported in workflow version "1"`)
	})

	t.Run("valid schema with default value", func(t *testing.T) {
		err := validateInputSpecs(map[string]InputSpec{
			"config": {
				Schema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"enabled": map[string]any{"type": "boolean"},
					},
				},
				Default: map[string]any{"enabled": true},
			},
		}, WorkflowVersion2)
		if err != nil {
			t.Fatalf("expected valid schema input to pass, got %v", err)
		}
	})
}

func TestShouldValidateInputValuesAndPrimitiveHelpers(t *testing.T) {
	t.Run("validate input values skips unknown and nil entries", func(t *testing.T) {
		spec := WorkflowSpec{
			Inputs: map[string]InputSpec{
				"count": {Type: "integer"},
			},
		}
		err := ValidateInputValues(spec, map[string]any{
			"missing": "ignored",
			"count":   nil,
		})
		if err != nil {
			t.Fatalf("expected unknown and nil values to be ignored, got %v", err)
		}
	})

	t.Run("validate input values accepts schema-backed values", func(t *testing.T) {
		spec := WorkflowSpec{
			Inputs: map[string]InputSpec{
				"config": {
					Schema: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"count": map[string]any{"type": "integer"},
						},
					},
				},
			},
		}
		err := ValidateInputValues(spec, map[string]any{
			"config": map[string]any{"count": 3},
		})
		if err != nil {
			t.Fatalf("expected valid schema-backed value to pass, got %v", err)
		}
	})

	t.Run("validateInputValue covers all supported primitive types", func(t *testing.T) {
		cases := []struct {
			name    string
			typ     string
			value   any
			wantErr string
		}{
			{name: "string ok", typ: "string", value: "hello"},
			{name: "string bad", typ: "string", value: 1, wantErr: "got int, want string"},
			{name: "integer int", typ: "integer", value: 7},
			{name: "integer float32 whole", typ: "integer", value: float32(7)},
			{name: "integer float64 fraction", typ: "integer", value: float64(7.5), wantErr: "want integer"},
			{name: "integer alias", typ: "integer", value: intAlias(9)},
			{name: "number float alias", typ: "number", value: floatAlias(2.5)},
			{name: "number bad", typ: "number", value: "bad", wantErr: "want number"},
			{name: "boolean ok", typ: "boolean", value: true},
			{name: "boolean bad", typ: "boolean", value: 1, wantErr: "want boolean"},
			{name: "array ok", typ: "array", value: []string{"a"}},
			{name: "array bad", typ: "array", value: map[string]int{"a": 1}, wantErr: "want array"},
			{name: "object ok", typ: "object", value: struct{ Name string }{Name: "x"}},
			{name: "object bad", typ: "object", value: []string{"a"}, wantErr: "want object"},
			{name: "missing type", typ: "", value: "value", wantErr: "type is required"},
			{name: "unsupported type", typ: "duration", value: "value", wantErr: `unsupported type "duration"`},
			{name: "nil value", typ: "string", value: nil},
		}
		for _, tt := range cases {
			t.Run(tt.name, func(t *testing.T) {
				err := validateInputValue(tt.typ, tt.value)
				if tt.wantErr == "" {
					if err != nil {
						t.Fatalf("expected validation to pass, got %v", err)
					}
					return
				}
				expectErrorContains(t, err, tt.wantErr)
			})
		}
	})

	t.Run("isInteger distinguishes direct and reflected numeric kinds", func(t *testing.T) {
		cases := []struct {
			name  string
			value any
			want  bool
		}{
			{name: "int", value: 3, want: true},
			{name: "float32 whole", value: float32(3), want: true},
			{name: "float64 fraction", value: float64(3.5), want: false},
			{name: "alias int", value: intAlias(8), want: true},
			{name: "alias float", value: floatAlias(8.5), want: false},
			{name: "unsigned alias", value: uintAlias(8), want: true},
			{name: "nil", value: nil, want: false},
		}
		for _, tt := range cases {
			t.Run(tt.name, func(t *testing.T) {
				if got := isInteger(tt.value); got != tt.want {
					t.Fatalf("expected %v, got %v", tt.want, got)
				}
			})
		}
	})

	t.Run("isNumber distinguishes numeric kinds from other values", func(t *testing.T) {
		cases := []struct {
			name  string
			value any
			want  bool
		}{
			{name: "int", value: 3, want: true},
			{name: "float32", value: float32(3.5), want: true},
			{name: "float64", value: float64(3.5), want: true},
			{name: "alias int", value: intAlias(8), want: true},
			{name: "alias float", value: floatAlias(8.5), want: true},
			{name: "array", value: [1]int{1}, want: false},
			{name: "bool", value: true, want: false},
			{name: "nil", value: nil, want: false},
		}
		for _, tt := range cases {
			t.Run(tt.name, func(t *testing.T) {
				if got := isNumber(tt.value); got != tt.want {
					t.Fatalf("expected %v, got %v", tt.want, got)
				}
			})
		}
	})

	t.Run("hasKind handles arrays, maps, structs, and invalid values", func(t *testing.T) {
		cases := []struct {
			name  string
			value any
			kinds []reflect.Kind
			want  bool
		}{
			{name: "slice", value: []string{"a"}, kinds: []reflect.Kind{reflect.Array, reflect.Slice}, want: true},
			{name: "array", value: [1]string{"a"}, kinds: []reflect.Kind{reflect.Array, reflect.Slice}, want: true},
			{name: "map", value: map[string]int{"a": 1}, kinds: []reflect.Kind{reflect.Map}, want: true},
			{name: "struct", value: struct{ Name string }{Name: "x"}, kinds: []reflect.Kind{reflect.Struct}, want: true},
			{name: "mismatch", value: true, kinds: []reflect.Kind{reflect.Map, reflect.Slice}, want: false},
			{name: "invalid", value: nil, kinds: []reflect.Kind{reflect.Map, reflect.Slice}, want: false},
		}
		for _, tt := range cases {
			t.Run(tt.name, func(t *testing.T) {
				if got := hasKind(tt.value, tt.kinds...); got != tt.want {
					t.Fatalf("expected %v, got %v", tt.want, got)
				}
			})
		}
	})
}

func TestShouldValidateWorkflowScopeBranches(t *testing.T) {
	t.Run("missing node id", func(t *testing.T) {
		err := validateWorkflowScope(WorkflowSpec{
			Version: WorkflowVersion2,
			Name:    "scope",
			Nodes: []NodeSpec{
				{Kind: NodeKindNoop},
			},
		}, nil, nil)
		expectErrorContains(t, err, "nodes[0].id is required")
	})

	t.Run("duplicate local node id", func(t *testing.T) {
		err := validateWorkflowScope(WorkflowSpec{
			Version: WorkflowVersion2,
			Name:    "scope",
			Nodes: []NodeSpec{
				{ID: "dup", Kind: NodeKindNoop},
				{ID: "dup", Kind: NodeKindNoop},
			},
		}, nil, nil)
		expectErrorContains(t, err, `duplicate node id "dup"`)
	})

	t.Run("duplicate outer node id", func(t *testing.T) {
		err := validateWorkflowScope(WorkflowSpec{
			Version: WorkflowVersion2,
			Name:    "scope",
			Nodes: []NodeSpec{
				{ID: "dup", Kind: NodeKindNoop},
			},
		}, nil, map[string]NodeSpec{
			"dup": {ID: "dup", Kind: NodeKindNoop},
		})
		expectErrorContains(t, err, `duplicate node id "dup"`)
	})

	t.Run("unknown dependency", func(t *testing.T) {
		err := validateWorkflowScope(WorkflowSpec{
			Version: WorkflowVersion2,
			Name:    "scope",
			Nodes: []NodeSpec{
				{ID: "start", Kind: NodeKindNoop, DependsOn: []string{"missing"}},
			},
		}, nil, nil)
		expectErrorContains(t, err, `node "start" depends on unknown node "missing"`)
	})

	t.Run("go_to_if requires when", func(t *testing.T) {
		err := validateWorkflowScope(WorkflowSpec{
			Version: WorkflowVersion2,
			Name:    "scope",
			Nodes: []NodeSpec{
				{ID: "start", Kind: NodeKindNoop, GoToIf: &GoToIfSpec{Target: "done"}},
				{ID: "done", Kind: NodeKindNoop},
			},
		}, nil, nil)
		expectErrorContains(t, err, `node "start" go_to_if.when is required`)
	})

	t.Run("go_to_if requires target", func(t *testing.T) {
		err := validateWorkflowScope(WorkflowSpec{
			Version: WorkflowVersion2,
			Name:    "scope",
			Nodes: []NodeSpec{
				{ID: "start", Kind: NodeKindNoop, GoToIf: &GoToIfSpec{When: "true"}},
			},
		}, nil, nil)
		expectErrorContains(t, err, `node "start" go_to_if.target is required`)
	})

	t.Run("go_to_if target must exist locally", func(t *testing.T) {
		err := validateWorkflowScope(WorkflowSpec{
			Version: WorkflowVersion2,
			Name:    "scope",
			Nodes: []NodeSpec{
				{ID: "start", Kind: NodeKindNoop, GoToIf: &GoToIfSpec{When: "true", Target: "missing"}},
			},
		}, nil, nil)
		expectErrorContains(t, err, `node "start" go_to_if.target references unknown node "missing"`)
	})

	t.Run("valid nested workflow scope recurses through child nodes", func(t *testing.T) {
		spec := WorkflowSpec{
			Version: WorkflowVersion2,
			Name:    "scope",
			Inputs: map[string]InputSpec{
				"items": {Type: "array"},
			},
			Nodes: []NodeSpec{
				{ID: "root", Kind: NodeKindNoop},
				{
					ID:      "group",
					Kind:    NodeKindMap,
					ForEach: "${inputs.items}",
					Nodes: []NodeSpec{
						{
							ID:         "first",
							Kind:       NodeKindNoop,
							DependsOn:  []string{"root"},
							When:       "${nodes.root.output}",
							ForEach:    "${nodes.root.output}",
							Prompt:     "${nodes.root.output}",
							Message:    "${nodes.root.output}",
							System:     "${nodes.root.output}",
							Command:    "${nodes.root.output}",
							Extension:  "${nodes.root.output}",
							Script:     "${nodes.root.output}",
							WorkingDir: "${nodes.root.output}",
							Input:      "${nodes.root.output}",
							GoToIf:     &GoToIfSpec{When: "${nodes.root.output}", Target: "second"},
							Env: map[string]string{
								"DATA": "${nodes.root.output}",
							},
							With: map[string]any{
								"items": []any{
									"${nodes.root.output}",
									map[string]any{"nested": "${nodes.root.output}"},
								},
							},
						},
						{ID: "second", Kind: NodeKindNoop},
					},
				},
			},
		}
		if err := validateWorkflowScope(spec, nil, nil); err != nil {
			t.Fatalf("expected nested scope to validate, got %v", err)
		}
	})
}

func TestShouldRejectNestedWorkflowScopeErrorsWhenChildrenAreInvalid(t *testing.T) {
	err := validateWorkflowScope(WorkflowSpec{
		Version: WorkflowVersion2,
		Name:    "nested-scope-error",
		Nodes: []NodeSpec{
			{ID: "root", Kind: NodeKindNoop},
			{
				ID:   "group",
				Kind: NodeKindMap,
				Nodes: []NodeSpec{
					{
						ID:        "child",
						Kind:      NodeKindNoop,
						DependsOn: []string{"missing"},
					},
				},
			},
		},
	}, nil, nil)
	expectErrorContains(t, err, `node "child" depends on unknown node "missing"`)
}

func TestShouldRejectNestedV1WorkflowScopeErrorsWhenChildrenUseV2Fields(t *testing.T) {
	err := validateV1WorkflowScope([]NodeSpec{
		{
			ID: "group",
			Nodes: []NodeSpec{
				{ID: "child", Kind: NodeKindNoop, Ref: "other"},
			},
		},
	}, WorkflowVersion1)
	expectErrorContains(t, err, `node ref is not supported in workflow version "1"`)
}

func TestShouldValidateNodeAndExtensionBranches(t *testing.T) {
	t.Run("validateNode covers kind-specific and numeric constraints", func(t *testing.T) {
		cases := []struct {
			name      string
			node      NodeSpec
			providers ProviderLookup
			wantErr   string
		}{
			{
				name: "agent prompt required",
				node: NodeSpec{
					ID:   "agent",
					Kind: NodeKindAgent,
				},
				wantErr: "agent prompt is required",
			},
			{
				name: "agent unknown provider",
				node: NodeSpec{
					ID:       "agent",
					Kind:     NodeKindAgent,
					Prompt:   "do it",
					Provider: "unknown",
				},
				providers: StaticProviderSet{"codex": {}},
				wantErr:   `unknown agent provider "unknown"`,
			},
			{
				name: "approval message required",
				node: NodeSpec{
					ID:   "approval",
					Kind: NodeKindApproval,
				},
				wantErr: "approval message is required",
			},
			{
				name: "bash command required",
				node: NodeSpec{
					ID:   "shell",
					Kind: NodeKindBash,
				},
				wantErr: "bash command is required",
			},
			{
				name: "transform operation required",
				node: NodeSpec{
					ID:   "transform",
					Kind: NodeKindTransform,
				},
				wantErr: "transform operation is required",
			},
			{
				name: "map requires nested nodes",
				node: NodeSpec{
					ID:   "map",
					Kind: NodeKindMap,
				},
				wantErr: "map nodes must define nested nodes",
			},
			{
				name: "unknown kind",
				node: NodeSpec{
					ID:   "mystery",
					Kind: NodeKind("mystery"),
				},
				wantErr: `unknown kind "mystery"`,
			},
			{
				name: "permission only on agent nodes",
				node: NodeSpec{
					ID:         "shell",
					Kind:       NodeKindBash,
					Command:    "echo ok",
					Permission: &PermissionSpec{Write: ptr(true)},
				},
				wantErr: "permission is only supported for agent nodes",
			},
			{
				name: "negative concurrency",
				node: NodeSpec{
					ID:          "shell",
					Kind:        NodeKindBash,
					Command:     "echo ok",
					Concurrency: -1,
				},
				wantErr: "concurrency must be greater than zero",
			},
			{
				name: "negative max items",
				node: NodeSpec{
					ID:       "shell",
					Kind:     NodeKindBash,
					Command:  "echo ok",
					MaxItems: -1,
				},
				wantErr: "max_items must be greater than zero",
			},
			{
				name: "negative retries",
				node: NodeSpec{
					ID:      "shell",
					Kind:    NodeKindBash,
					Command: "echo ok",
					Retries: -1,
				},
				wantErr: "retries must be >= 0",
			},
			{
				name: "negative timeout",
				node: NodeSpec{
					ID:      "shell",
					Kind:    NodeKindBash,
					Command: "echo ok",
					Timeout: -1,
				},
				wantErr: "timeout must be >= 0",
			},
			{
				name: "agent defaults provider when registry is absent",
				node: NodeSpec{
					ID:     "agent",
					Kind:   NodeKindAgent,
					Prompt: "do it",
				},
			},
			{
				name: "for each with implicit concurrency",
				node: NodeSpec{
					ID:          "loop",
					Kind:        NodeKindBash,
					Command:     "echo ok",
					ForEach:     "${inputs.items}",
					Concurrency: 0,
				},
			},
		}

		for _, tt := range cases {
			t.Run(tt.name, func(t *testing.T) {
				err := validateNode(nil, tt.node, tt.providers)
				if tt.wantErr == "" {
					if err != nil {
						t.Fatalf("expected node to validate, got %v", err)
					}
					return
				}
				expectErrorContains(t, err, tt.wantErr)
			})
		}
	})

	t.Run("validateExtensionNode covers whitespace and defaulting branches", func(t *testing.T) {
		cases := []struct {
			name    string
			node    NodeSpec
			wantErr string
		}{
			{
				name: "runtime whitespace",
				node: NodeSpec{
					Extension: "jira",
					Script:    "main.ts",
					Runtime:   " bun",
				},
				wantErr: "extension runtime must not contain leading or trailing whitespace",
			},
			{
				name: "mode whitespace",
				node: NodeSpec{
					Extension: "jira",
					Script:    "main.ts",
					Mode:      " oneshot",
				},
				wantErr: "extension mode must not contain leading or trailing whitespace",
			},
			{
				name: "defaults",
				node: NodeSpec{
					Extension: "jira",
					Script:    "main.ts",
				},
			},
			{
				name: "unsupported script extension",
				node: NodeSpec{
					Extension: "jira",
					Script:    "main.txt",
				},
				wantErr: "extension script must be a JavaScript or TypeScript file",
			},
			{
				name: "dot script escapes extension directory",
				node: NodeSpec{
					Extension: "jira",
					Script:    ".",
				},
				wantErr: "extension script must not escape the extension directory",
			},
		}
		for _, tt := range cases {
			t.Run(tt.name, func(t *testing.T) {
				err := validateExtensionNode(tt.node)
				if tt.wantErr == "" {
					if err != nil {
						t.Fatalf("expected extension node to validate, got %v", err)
					}
					return
				}
				expectErrorContains(t, err, tt.wantErr)
			})
		}
	})

	t.Run("validateArtifacts rejects empty paths", func(t *testing.T) {
		err := validateArtifacts([]ArtifactSpec{{Name: "report", Path: " "}})
		expectErrorContains(t, err, "artifacts[0].path is required")
	})
}

func TestShouldHonorCustomProviderRegistriesWhenValidatingNodesAndWorktrees(t *testing.T) {
	t.Run("validateWorktree accepts a custom registered provider", func(t *testing.T) {
		err := validateWorktree(WorktreeSpec{
			Enabled:  true,
			Provider: "custom",
			Base:     "current",
			Merge:    WorktreeMergeSpec{Strategy: "deterministic", OnConflict: "agent"},
			Cleanup:  WorktreeCleanupSpec{OnSuccess: ptr(true), OnFailure: "keep"},
		}, StaticProviderSet{"custom": {}})
		if err != nil {
			t.Fatalf("expected custom worktree provider to validate, got %v", err)
		}
	})

	t.Run("validateNode accepts a custom registered agent provider", func(t *testing.T) {
		err := validateNode(nil, NodeSpec{
			ID:       "agent",
			Kind:     NodeKindAgent,
			Prompt:   "do it",
			Provider: "custom",
		}, StaticProviderSet{"custom": {}})
		if err != nil {
			t.Fatalf("expected custom agent provider to validate, got %v", err)
		}
	})
}

func TestShouldRejectUnknownNodeReferencesInEveryField(t *testing.T) {
	scope := map[string]NodeSpec{
		"root": {ID: "root", Kind: NodeKindNoop},
	}
	cases := []struct {
		name    string
		node    NodeSpec
		wantErr string
	}{
		{
			name: "go_to_if when",
			node: NodeSpec{
				ID:     "node",
				GoToIf: &GoToIfSpec{When: "${nodes.missing.output}", Target: "root"},
			},
			wantErr: `go_to_if.when: unknown node reference "missing"`,
		},
		{
			name: "for_each",
			node: NodeSpec{
				ID:      "node",
				ForEach: "${nodes.missing.output}",
			},
			wantErr: `for_each: unknown node reference "missing"`,
		},
		{
			name: "prompt",
			node: NodeSpec{
				ID:     "node",
				Prompt: "${nodes.missing.output}",
			},
			wantErr: `prompt: unknown node reference "missing"`,
		},
		{
			name: "message",
			node: NodeSpec{
				ID:      "node",
				Message: "${nodes.missing.output}",
			},
			wantErr: `message: unknown node reference "missing"`,
		},
		{
			name: "system",
			node: NodeSpec{
				ID:     "node",
				System: "${nodes.missing.output}",
			},
			wantErr: `system: unknown node reference "missing"`,
		},
		{
			name: "extension",
			node: NodeSpec{
				ID:        "node",
				Extension: "${nodes.missing.output}",
			},
			wantErr: `extension: unknown node reference "missing"`,
		},
		{
			name: "script",
			node: NodeSpec{
				ID:     "node",
				Script: "${nodes.missing.output}",
			},
			wantErr: `script: unknown node reference "missing"`,
		},
		{
			name: "working dir",
			node: NodeSpec{
				ID:         "node",
				WorkingDir: "${nodes.missing.output}",
			},
			wantErr: `working_dir: unknown node reference "missing"`,
		},
		{
			name: "input",
			node: NodeSpec{
				ID:    "node",
				Input: "${nodes.missing.output}",
			},
			wantErr: `input: unknown node reference "missing"`,
		},
		{
			name: "env",
			node: NodeSpec{
				ID: "node",
				Env: map[string]string{
					"DATA": "${nodes.missing.output}",
				},
			},
			wantErr: `env.DATA: unknown node reference "missing"`,
		},
		{
			name: "with array",
			node: NodeSpec{
				ID: "node",
				With: map[string]any{
					"items": []any{"${nodes.missing.output}"},
				},
			},
			wantErr: `with.items[0]: unknown node reference "missing"`,
		},
		{
			name: "with map",
			node: NodeSpec{
				ID: "node",
				With: map[string]any{
					"nested": map[string]any{
						"item": "${nodes.missing.output}",
					},
				},
			},
			wantErr: `with.nested.item: unknown node reference "missing"`,
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			expectErrorContains(t, validateNodeReferences(tt.node, scope), tt.wantErr)
		})
	}
}

func TestShouldValidateOutputsAndNodeOutputsBranches(t *testing.T) {
	t.Run("workflow outputs require a name", func(t *testing.T) {
		err := validateWorkflowOutputs(map[string]OutputSpec{
			"": {Value: "ok"},
		}, map[string]NodeSpec{
			"root": {ID: "root", Kind: NodeKindNoop},
		})
		expectErrorContains(t, err, "outputs must not contain an empty name")
	})

	t.Run("workflow outputs reject invalid schema declarations", func(t *testing.T) {
		err := validateWorkflowOutputs(map[string]OutputSpec{
			"result": {
				Value: "${nodes.root.output}",
				Schema: map[string]any{
					"type": "unknown",
				},
			},
		}, map[string]NodeSpec{
			"root": {ID: "root", Kind: NodeKindNoop},
		})
		expectErrorContains(t, err, "outputs.result.schema: unsupported schema type")
	})

	t.Run("workflow outputs accept valid references", func(t *testing.T) {
		err := validateWorkflowOutputs(map[string]OutputSpec{
			"result": {Value: "${nodes.root.output}", Type: "string"},
		}, map[string]NodeSpec{
			"root": {ID: "root", Kind: NodeKindNoop},
		})
		if err != nil {
			t.Fatalf("expected workflow outputs to validate, got %v", err)
		}
	})

	t.Run("workflow outputs reject non-expanded node output references", func(t *testing.T) {
		err := validateWorkflowOutputs(map[string]OutputSpec{
			"result": {Value: "${nodes.root.outputs}"},
		}, map[string]NodeSpec{
			"root": {ID: "root", Kind: NodeKindNoop},
		})
		expectErrorContains(t, err, `outputs.result: nodes.root.outputs is invalid because node "root" is not expanded`)
	})

	t.Run("node outputs require a name and recurse into nested nodes", func(t *testing.T) {
		err := validateNodeOutputs([]NodeSpec{
			{
				ID:   "parent",
				Kind: NodeKindNoop,
				Outputs: map[string]NodeOutputSpec{
					"": {Type: "string"},
				},
				Nodes: []NodeSpec{
					{
						ID:   "child",
						Kind: NodeKindNoop,
						Outputs: map[string]NodeOutputSpec{
							"result": {Type: "string", Schema: map[string]any{"type": "string"}},
						},
					},
				},
			},
		})
		expectErrorContains(t, err, `node "parent" outputs must not contain an empty name`)
	})

	t.Run("node outputs recurse into nested nodes", func(t *testing.T) {
		err := validateNodeOutputs([]NodeSpec{
			{
				ID:   "parent",
				Kind: NodeKindNoop,
				Outputs: map[string]NodeOutputSpec{
					"result": {Type: "string", Schema: map[string]any{"type": "string"}},
				},
				Nodes: []NodeSpec{
					{
						ID:   "child",
						Kind: NodeKindNoop,
						Outputs: map[string]NodeOutputSpec{
							"nested": {Type: "integer", Schema: map[string]any{"type": "integer"}},
						},
					},
				},
			},
		})
		if err != nil {
			t.Fatalf("expected nested node outputs to validate, got %v", err)
		}
	})

	t.Run("node outputs reject invalid schema declarations in nested nodes", func(t *testing.T) {
		err := validateNodeOutputs([]NodeSpec{
			{
				ID:   "parent",
				Kind: NodeKindNoop,
				Outputs: map[string]NodeOutputSpec{
					"result": {Type: "string", Schema: map[string]any{"type": "string"}},
				},
				Nodes: []NodeSpec{
					{
						ID:   "child",
						Kind: NodeKindNoop,
						Outputs: map[string]NodeOutputSpec{
							"nested": {Schema: map[string]any{"type": "unknown"}},
						},
					},
				},
			},
		})
		expectErrorContains(t, err, `nodes.child.outputs.nested.schema: unsupported schema type`)
	})
}

func TestShouldNormalizeArtifactKeysAndDetectReservedNames(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		want     string
		reserved bool
	}{
		{name: "trim and normalize punctuation", input: " Report-1 ", want: "report_1"},
		{name: "collapse reserved output name", input: "stdout.txt", want: "stdout_txt", reserved: true},
		{name: "reserved json result", input: "Result.JSON", want: "result_json", reserved: true},
		{name: "slashes become underscores", input: "nested/path", want: "nested_path"},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			got := normalizeArtifactKey(tt.input)
			if got != tt.want {
				t.Fatalf("expected normalized key %q, got %q", tt.want, got)
			}
			if gotReserved := isReservedArtifactKey(got); gotReserved != tt.reserved {
				t.Fatalf("expected reserved=%v, got %v for %q", tt.reserved, gotReserved, got)
			}
		})
	}
}

func TestShouldValidateAllowedOutputScopeRoots(t *testing.T) {
	t.Run("accepts allowed roots and ignores quoted literals", func(t *testing.T) {
		err := validateAllowedOutputScopeRoots("outputs.result", "${inputs.name} ${vars.env} ${secrets.token} ${nodes.root.output} ${run.cwd} 'ctx.value' \"ctx.value\"")
		if err != nil {
			t.Fatalf("expected allowed roots to validate, got %v", err)
		}
	})

	t.Run("rejects invalid roots", func(t *testing.T) {
		err := validateAllowedOutputScopeRoots("outputs.result", "${ctx.value}")
		expectErrorContains(t, err, `outputs.result: invalid reference "ctx"`)
	})
}

func TestShouldValidateExpressionBranchesAcrossWorkflow(t *testing.T) {
	t.Run("rich workflow expressions validate across nodes, outputs, and hooks", func(t *testing.T) {
		spec := &WorkflowSpec{
			Version: WorkflowVersion2,
			Name:    "expressions",
			Inputs: map[string]InputSpec{
				"name":  {Type: "string"},
				"items": {Type: "array"},
			},
			Vars: map[string]any{
				"env": "dev",
			},
			Secrets: map[string]SecretSpec{
				"token": {Env: "TOKEN"},
			},
			Nodes: []NodeSpec{
				{
					ID:   "root",
					Kind: NodeKindNoop,
				},
				{
					ID:         "task",
					Kind:       NodeKindBash,
					When:       "len(inputs.items) > 0 && success('root')",
					ForEach:    "${inputs.items}",
					Command:    "echo ${inputs.name} ${vars.env} ${secrets.token} ${nodes.root.output}",
					WorkingDir: "${run.cwd}",
					Input:      "${default(nodes.root.output, 'fallback')}",
					Env: map[string]string{
						"CFG": "${inputs.name}",
					},
					GoToIf: &GoToIfSpec{
						When:   "success('root')",
						Target: "root",
					},
					With: map[string]any{
						"list": []any{
							"${inputs.name}",
							map[string]any{
								"nested": "${nodes.root.output}",
							},
						},
					},
					Nodes: []NodeSpec{
						{
							ID:      "child",
							Kind:    NodeKindNoop,
							Prompt:  "child ${inputs.name}",
							Message: "message ${vars.env}",
							System:  "system ${secrets.token}",
						},
					},
				},
			},
			Outputs: map[string]OutputSpec{
				"result": {Value: "${nodes.root.output}", Type: "string"},
			},
			Hooks: []HookSpec{
				{Phase: "before_run", Kind: "bash", Command: "echo ${inputs.name}"},
			},
		}

		if err := validateExpressionsInWorkflow(spec); err != nil {
			t.Fatalf("expected expressions to validate, got %v", err)
		}
		if got := flattenNodeScope(spec.Nodes); len(got) != 3 {
			t.Fatalf("expected flattenNodeScope to collect nested nodes, got %d entries", len(got))
		}
	})

	t.Run("raw expressions reject invalid syntax", func(t *testing.T) {
		spec := &WorkflowSpec{
			Version: WorkflowVersion2,
			Name:    "expressions",
			Nodes: []NodeSpec{
				{
					ID:      "bad",
					Kind:    NodeKindBash,
					When:    "len(inputs.items) >",
					Command: "echo ok",
				},
			},
		}

		err := validateExpressionsInWorkflow(spec)
		expectErrorContains(t, err, `node bad.when: expression compile error`)
	})

	t.Run("template expressions reject invalid syntax", func(t *testing.T) {
		spec := &WorkflowSpec{
			Version: WorkflowVersion2,
			Name:    "expressions",
			Nodes: []NodeSpec{
				{
					ID:      "bad",
					Kind:    NodeKindBash,
					Prompt:  "hello ${inputs.name + }",
					Command: "echo ok",
				},
			},
		}

		err := validateExpressionsInWorkflow(spec)
		expectErrorContains(t, err, `node bad.prompt: expression "inputs.name +" compile error`)
	})

	t.Run("go_to_if raw expressions reject invalid syntax", func(t *testing.T) {
		spec := &WorkflowSpec{
			Version: WorkflowVersion2,
			Name:    "expressions",
			Nodes: []NodeSpec{
				{
					ID:      "bad",
					Kind:    NodeKindBash,
					When:    "true",
					Command: "echo ok",
					GoToIf:  &GoToIfSpec{When: "len(inputs.items) >", Target: "bad"},
				},
			},
		}

		err := validateExpressionsInWorkflow(spec)
		expectErrorContains(t, err, `node bad.go_to_if.when: expression compile error`)
	})

	t.Run("environment templates reject invalid syntax", func(t *testing.T) {
		spec := &WorkflowSpec{
			Version: WorkflowVersion2,
			Name:    "expressions",
			Nodes: []NodeSpec{
				{
					ID:      "bad",
					Kind:    NodeKindBash,
					Command: "echo ok",
					Env: map[string]string{
						"CFG": "hello ${inputs.name + }",
					},
				},
			},
		}

		err := validateExpressionsInWorkflow(spec)
		expectErrorContains(t, err, `node bad.env.CFG: expression "inputs.name +" compile error`)
	})

	t.Run("with values reject invalid array and map expressions", func(t *testing.T) {
		arraySpec := &WorkflowSpec{
			Version: WorkflowVersion2,
			Name:    "expressions",
			Nodes: []NodeSpec{
				{
					ID:      "bad",
					Kind:    NodeKindBash,
					Command: "echo ok",
					With: map[string]any{
						"items": []any{"hello ${inputs.name + }"},
					},
				},
			},
		}
		expectErrorContains(t, validateExpressionsInWorkflow(arraySpec), `node bad.with.items[0]: expression "inputs.name +" compile error`)

		mapSpec := &WorkflowSpec{
			Version: WorkflowVersion2,
			Name:    "expressions",
			Nodes: []NodeSpec{
				{
					ID:      "bad",
					Kind:    NodeKindBash,
					Command: "echo ok",
					With: map[string]any{
						"nested": map[string]any{
							"item": "hello ${inputs.name + }",
						},
					},
				},
			},
		}
		expectErrorContains(t, validateExpressionsInWorkflow(mapSpec), `node bad.with.nested.item: expression "inputs.name +" compile error`)
	})

	t.Run("output expressions reject invalid syntax and unknown references", func(t *testing.T) {
		templateSpec := &WorkflowSpec{
			Version: WorkflowVersion2,
			Name:    "expressions",
			Nodes:   []NodeSpec{{ID: "root", Kind: NodeKindNoop}},
			Outputs: map[string]OutputSpec{
				"result": {Value: "${inputs.name + }"},
			},
		}
		expectErrorContains(t, validateExpressionsInWorkflow(templateSpec), `outputs.result.value: expression "inputs.name +" compile error`)

		refSpec := &WorkflowSpec{
			Version: WorkflowVersion2,
			Name:    "expressions",
			Nodes:   []NodeSpec{{ID: "root", Kind: NodeKindNoop}},
			Outputs: map[string]OutputSpec{
				"result": {Value: "${nodes.missing.output}"},
			},
		}
		expectErrorContains(t, validateExpressionsInWorkflow(refSpec), `outputs.result: unknown node reference "missing"`)
	})

	t.Run("hook commands reject invalid syntax", func(t *testing.T) {
		spec := &WorkflowSpec{
			Version: WorkflowVersion2,
			Name:    "expressions",
			Nodes:   []NodeSpec{{ID: "root", Kind: NodeKindNoop}},
			Hooks: []HookSpec{
				{Phase: "before_run", Kind: "bash", Command: "echo ${inputs.name + }"},
			},
		}

		err := validateExpressionsInWorkflow(spec)
		expectErrorContains(t, err, `hooks[0].command: expression "inputs.name +" compile error`)
	})

	t.Run("child nodes recurse through expression validation", func(t *testing.T) {
		spec := &WorkflowSpec{
			Version: WorkflowVersion2,
			Name:    "expressions",
			Nodes: []NodeSpec{
				{ID: "root", Kind: NodeKindNoop},
				{
					ID:      "parent",
					Kind:    NodeKindNoop,
					Command: "echo ok",
					Nodes: []NodeSpec{
						{
							ID:     "child",
							Kind:   NodeKindNoop,
							Prompt: "hello ${inputs.name + }",
						},
					},
				},
			},
		}

		err := validateExpressionsInWorkflow(spec)
		expectErrorContains(t, err, `node child.prompt: expression "inputs.name +" compile error`)
	})
}
