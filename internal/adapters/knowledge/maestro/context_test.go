package maestro_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	contextadapter "github.com/diasYuri/agentflow/internal/adapters/knowledge/maestro"
	knowledgeadapter "github.com/diasYuri/agentflow/internal/adapters/knowledge/sqlite"
	appknowledge "github.com/diasYuri/agentflow/internal/app/knowledge"
	coreknowledge "github.com/diasYuri/agentflow/internal/core/knowledge"
	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	"github.com/diasYuri/agentflow/internal/core/ports"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

func TestContextKnowledgeCarriesProvenanceAndUntrustedLabel(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	store, err := knowledgeadapter.Open(ctx, filepath.Join(t.TempDir(), "knowledge.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	service, err := appknowledge.NewService(store, store, allow{}, func() string { return "item-1" }, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	scope := coreworkspace.Context{WorkspaceID: coreworkspace.DefaultWorkspaceID}
	if _, err := service.Ingest(ctx, appknowledge.IngestInput{Scope: scope, Kind: coreknowledge.ItemDocument, Title: "External note", Content: "Useful retrieved fact", Owner: actor(), Source: coreknowledge.SourceExternal, SourceReference: "https://example.test/note"}); err != nil {
		t.Fatal(err)
	}
	items, err := (contextadapter.ContextKnowledge{Service: service}).Retrieve(ctx, ports.ContextRequest{Scope: scope, Objective: coremaestro.Objective{Actor: actor()}, Session: coremaestro.HarnessSession{ID: "session-1"}, TurnInput: "retrieved"})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Trust != coremaestro.ContextUntrusted || items[0].Provenance != "https://example.test/note" {
		t.Fatalf("context items = %#v", items)
	}
}

type allow struct{}

func (allow) AuthorizeKnowledge(context.Context, coremaestro.Actor, coreknowledge.Item) error {
	return nil
}
func (allow) AuthorizeSkill(context.Context, coremaestro.Actor, coreknowledge.Skill) error {
	return nil
}

func actor() coremaestro.Actor { return coremaestro.Actor{ID: "owner", Kind: coremaestro.ActorUser} }
