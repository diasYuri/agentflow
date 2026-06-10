package workflow

import "testing"

func TestBuildPlanCoversExternalScopeAndCyclePathBranches(t *testing.T) {
	t.Run("child nodes can depend on outer scope nodes", func(t *testing.T) {
		spec := WorkflowSpec{
			Version: "1",
			Name:    "nested",
			Nodes: []NodeSpec{
				{ID: "outer", Kind: NodeKindNoop},
				{
					ID:      "group",
					Kind:    NodeKindMap,
					ForEach: "${inputs.items}",
					Nodes: []NodeSpec{
						{ID: "child", Kind: NodeKindNoop, DependsOn: []string{"outer"}},
					},
				},
			},
		}

		plan, err := BuildPlan(spec)
		if err != nil {
			t.Fatalf("expected nested plan to build, got %v", err)
		}
		childPlan := plan.Nodes["group"].ChildPlan
		if childPlan == nil {
			t.Fatal("expected child plan")
		}
		if _, ok := childPlan.Nodes["child"]; !ok {
			t.Fatal("expected child node in nested plan")
		}
	})

	t.Run("shared dependencies keep topo from revisiting completed nodes", func(t *testing.T) {
		spec := WorkflowSpec{
			Version: "1",
			Name:    "shared-deps",
			Nodes: []NodeSpec{
				{ID: "root", Kind: NodeKindNoop},
				{ID: "left", Kind: NodeKindNoop, DependsOn: []string{"root"}},
				{ID: "right", Kind: NodeKindNoop, DependsOn: []string{"root"}},
			},
		}

		plan, err := BuildPlan(spec)
		if err != nil {
			t.Fatalf("expected plan to build, got %v", err)
		}
		if got := len(plan.Order); got != 3 {
			t.Fatalf("expected three nodes in order, got %d", got)
		}
	})

	t.Run("topo ignores dependencies that are absent from the node map", func(t *testing.T) {
		nodes := map[string]PlannedNode{
			"only": {
				Spec:         NodeSpec{ID: "only", Kind: NodeKindNoop},
				Dependencies: []string{"missing"},
				Index:        0,
			},
		}

		order, err := topo(nodes, nil)
		if err != nil {
			t.Fatalf("expected topo to ignore missing dependencies, got %v", err)
		}
		if len(order) != 1 || order[0] != "only" {
			t.Fatalf("unexpected order: %#v", order)
		}
	})

	t.Run("topo sorts multiple dependencies by index before visiting them", func(t *testing.T) {
		nodes := map[string]PlannedNode{
			"a": {
				Spec:  NodeSpec{ID: "a", Kind: NodeKindNoop},
				Index: 0,
			},
			"b": {
				Spec:  NodeSpec{ID: "b", Kind: NodeKindNoop},
				Index: 1,
			},
			"c": {
				Spec:         NodeSpec{ID: "c", Kind: NodeKindNoop},
				Dependencies: []string{"b", "a"},
				Index:        2,
			},
		}

		order, err := topo(nodes, nil)
		if err != nil {
			t.Fatalf("expected topo to sort dependencies, got %v", err)
		}
		if len(order) != 3 {
			t.Fatalf("unexpected order: %#v", order)
		}
		if order[0] != "a" || order[1] != "b" || order[2] != "c" {
			t.Fatalf("expected dependency order a, b, c, got %#v", order)
		}
	})

	t.Run("nested child errors bubble out of recursive build", func(t *testing.T) {
		spec := WorkflowSpec{
			Version: "1",
			Name:    "nested-error",
			Nodes: []NodeSpec{
				{
					ID:   "group",
					Kind: NodeKindMap,
					Nodes: []NodeSpec{
						{ID: "child", Kind: NodeKindNoop, DependsOn: []string{"missing"}},
					},
				},
			},
		}

		if _, err := BuildPlan(spec); err == nil {
			t.Fatal("expected error")
		}
	})

	t.Run("forward jumps are rejected after order is computed", func(t *testing.T) {
		spec := WorkflowSpec{
			Version: "1",
			Name:    "forward-jump",
			Nodes: []NodeSpec{
				{
					ID:   "check",
					Kind: NodeKindNoop,
					GoToIf: &GoToIfSpec{
						When:   "true",
						Target: "done",
					},
				},
				{ID: "done", Kind: NodeKindNoop},
			},
		}

		if _, err := BuildPlan(spec); err == nil {
			t.Fatal("expected error")
		}
	})

	t.Run("unknown jump targets are rejected", func(t *testing.T) {
		spec := WorkflowSpec{
			Version: "1",
			Name:    "unknown-jump",
			Nodes: []NodeSpec{
				{
					ID:   "check",
					Kind: NodeKindNoop,
					GoToIf: &GoToIfSpec{
						When:   "true",
						Target: "missing",
					},
				},
			},
		}

		if _, err := BuildPlan(spec); err == nil {
			t.Fatal("expected error")
		}
	})

	t.Run("cyclePath returns the input id when the stack does not contain it", func(t *testing.T) {
		if got := cyclePath([]string{"a", "b"}, "c"); got != "c" {
			t.Fatalf("expected c, got %q", got)
		}
	})
}
