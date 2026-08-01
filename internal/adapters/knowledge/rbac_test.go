package knowledge_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	knowledgeadapter "github.com/diasYuri/agentflow/internal/adapters/knowledge"
	knowledgesqlite "github.com/diasYuri/agentflow/internal/adapters/knowledge/sqlite"
	coreknowledge "github.com/diasYuri/agentflow/internal/core/knowledge"
	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

func TestRBACBootstrapsLocalOwnerAndEnforcesClassification(t *testing.T) {
	ctx := context.Background()
	store, err := knowledgesqlite.Open(ctx, filepath.Join(t.TempDir(), "knowledge.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	authorizer, err := knowledgeadapter.NewRBACAuthorizer(store, func() string { return "owner" })
	if err != nil {
		t.Fatal(err)
	}
	scope := coreworkspace.Context{WorkspaceID: coreworkspace.DefaultWorkspaceID}
	owner := coremaestro.Actor{ID: "owner", Kind: coremaestro.ActorUser}
	item := coreknowledge.Item{ID: "item", Scope: scope, Kind: coreknowledge.ItemDocument, Title: "secret", Content: "secret", Classification: coreknowledge.ClassificationRestricted, Trust: coreknowledge.TrustTrusted, Owner: owner, Provenance: coreknowledge.Provenance{Source: coreknowledge.SourceInternal, Reference: "test", ContentHash: coreknowledge.ContentHash("secret"), ObservedAt: time.Now()}, CreatedAt: time.Now(), UpdatedAt: time.Now(), Version: 1}
	if err := authorizer.AuthorizeKnowledge(ctx, owner, item); err != nil {
		t.Fatal(err)
	}
	if err := store.GrantKnowledgeRole(ctx, coreknowledge.Membership{Scope: scope, Principal: "reader", Role: coreknowledge.RoleReader}); err != nil {
		t.Fatal(err)
	}
	err = authorizer.AuthorizeKnowledge(ctx, coremaestro.Actor{ID: "reader", Kind: coremaestro.ActorUser}, item)
	if !errors.Is(err, coreknowledge.ErrForbidden) {
		t.Fatalf("reader error = %v", err)
	}
}
