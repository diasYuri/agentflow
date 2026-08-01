package maestro

import (
	"testing"

	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

func TestBuildContextBundleOrdersAndBudgetsDeterministically(t *testing.T) {
	scope := coreworkspace.Context{}
	bundle, err := BuildContextBundle(scope, 5, []ContextItem{
		{Reference: "history-b", Scope: scope, Origin: ContextOriginHistory, Trust: ContextUntrusted, Inclusion: ContextPreferred, Priority: 2, Tokens: 2, Content: "b"},
		{Reference: "history-a", Scope: scope, Origin: ContextOriginHistory, Trust: ContextUntrusted, Inclusion: ContextPreferred, Priority: 2, Tokens: 2, Content: "a"},
		{Reference: "objective", Scope: scope, Origin: ContextOriginObjective, Trust: ContextTrusted, Inclusion: ContextRequired, Priority: 1, Tokens: 3, Content: "goal"},
		{Reference: "other", Scope: coreworkspace.Context{ProjectName: "other"}, Origin: ContextOriginHistory, Trust: ContextUntrusted, Inclusion: ContextPreferred, Tokens: 1, Content: "must not leak"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if bundle.UsedTokens != 5 || len(bundle.Items) != 2 {
		t.Fatalf("bundle = %#v", bundle)
	}
	if bundle.Items[0].Reference != "objective" || bundle.Items[1].Reference != "history-a" {
		t.Fatalf("items not deterministically ordered: %#v", bundle.Items)
	}
	if len(bundle.References) != 2 || bundle.References[1].Trust != ContextUntrusted {
		t.Fatalf("references = %#v", bundle.References)
	}
}

func TestBuildContextBundleRejectsNegativeBudget(t *testing.T) {
	if _, err := BuildContextBundle(coreworkspace.Context{}, -1, nil); err == nil {
		t.Fatal("expected invalid budget")
	}
}
