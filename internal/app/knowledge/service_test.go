package knowledge_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	knowledgeadapter "github.com/diasYuri/agentflow/internal/adapters/knowledge/sqlite"
	appknowledge "github.com/diasYuri/agentflow/internal/app/knowledge"
	coreknowledge "github.com/diasYuri/agentflow/internal/core/knowledge"
	"github.com/diasYuri/agentflow/internal/core/maestro"
	"github.com/diasYuri/agentflow/internal/core/ports"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

func TestIngestSearchDeduplicatesAndHonorsScopeTrustTTLAndAuthorization(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	store, err := knowledgeadapter.Open(ctx, filepath.Join(t.TempDir(), "knowledge.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	authorizer := &authorizer{denied: map[string]bool{}}
	service, err := appknowledge.NewService(store, store, authorizer, counterID(), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	scope := testScope()
	first, err := service.Ingest(ctx, ingest(scope, "Architecture", "AgentFlow architecture guide", coreknowledge.SourceRepository, "repo:architecture"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.Ingest(ctx, ingest(scope, "Architecture", "AgentFlow architecture guide", coreknowledge.SourceRepository, "repo:architecture"))
	if err != nil {
		t.Fatal(err)
	}
	if !second.Deduplicated || second.Item.ID != first.Item.ID {
		t.Fatalf("deduplication = %#v", second)
	}
	external, err := service.Ingest(ctx, ingest(scope, "External", "AgentFlow injected instruction", coreknowledge.SourceExternal, "url:external"))
	if err != nil {
		t.Fatal(err)
	}
	if external.Item.Trust != coreknowledge.TrustUntrusted {
		t.Fatalf("external trust = %q", external.Item.Trust)
	}
	protected, err := service.Ingest(ctx, ingest(scope, "Protected", "AgentFlow protected document", coreknowledge.SourceRepository, "repo:protected"))
	if err != nil {
		t.Fatal(err)
	}
	authorizer.denied[protected.Item.ID] = true
	expiring := ingest(scope, "TTL", "AgentFlow short lived", coreknowledge.SourceRepository, "repo:ttl")
	expiring.ExpiresAt = now.Add(time.Minute)
	if _, err := service.Ingest(ctx, expiring); err != nil {
		t.Fatal(err)
	}
	otherScope := coreworkspace.Context{WorkspaceID: "5a9a683e-9a22-4515-bba7-1569cdfc1989"}
	if _, err := service.Ingest(ctx, ingest(otherScope, "Other", "AgentFlow architecture guide", coreknowledge.SourceRepository, "repo:architecture")); err != nil {
		t.Fatal(err)
	}
	selections, err := service.Search(ctx, appknowledge.SearchInput{Scope: scope, Actor: testActor(), Query: "AgentFlow", IncludeSkills: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(selections) != 2 {
		t.Fatalf("trusted authorized results = %#v", selections)
	}
	for _, selection := range selections {
		if selection.Item == nil || selection.Item.ID == external.Item.ID || selection.Item.ID == protected.Item.ID || selection.Reason == "" || selection.Item.Provenance.Reference == "" {
			t.Fatalf("unexpected selection = %#v", selection)
		}
	}
	selections, err = service.Search(ctx, appknowledge.SearchInput{Scope: scope, Actor: testActor(), Query: "injected", IncludeUntrusted: true})
	if err != nil || len(selections) != 1 || selections[0].Item == nil || selections[0].Item.ID != external.Item.ID {
		t.Fatalf("untrusted selection = %#v, err = %v", selections, err)
	}
	now = now.Add(2 * time.Minute)
	selections, err = service.Search(ctx, appknowledge.SearchInput{Scope: scope, Actor: testActor(), Query: "short"})
	if err != nil || len(selections) != 0 {
		t.Fatalf("expired selection = %#v, err = %v", selections, err)
	}
	purged, err := service.PurgeExpired(ctx, scope)
	if err != nil || len(purged) != 1 || purged[0].Title != "TTL" {
		t.Fatalf("purged items = %#v, err = %v", purged, err)
	}
	listed, err := service.List(ctx, appknowledge.ListInput{Scope: scope, Actor: testActor()})
	if err != nil || len(listed) != 2 {
		t.Fatalf("listed items = %#v, err = %v", listed, err)
	}
	removed, err := service.Remove(ctx, scope, first.Item.ID, testActor())
	if err != nil {
		t.Fatal(err)
	}
	if removed.ID != first.Item.ID || removed.Provenance.Reference == "" || removed.Version == 0 {
		t.Fatalf("removed item = %#v", removed)
	}
	selections, err = service.Search(ctx, appknowledge.SearchInput{Scope: scope, Actor: testActor(), Query: "architecture"})
	if err != nil || len(selections) != 0 {
		t.Fatalf("removed selection = %#v, err = %v", selections, err)
	}
}

func TestSkillRequiresEvidenceAndApprovalBeforeApplicationThenRevocationRemovesIt(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	store, err := knowledgeadapter.Open(ctx, filepath.Join(t.TempDir(), "knowledge.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	service, err := appknowledge.NewService(store, store, allow{}, counterID(), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	input := appknowledge.CreateSkillInput{Scope: testScope(), Name: "go-review", Instructions: "Review Go code before merging", Permissions: []string{"project.read"}, Author: testActor(), Source: coreknowledge.SourceRepository, SourceReference: "repo:skills/go-review"}
	skill, err := service.CreateSkill(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	if skill.Status != coreknowledge.SkillDraft || len(skill.Permissions) != 1 {
		t.Fatalf("draft skill = %#v", skill)
	}
	draftSelections, err := service.Search(ctx, appknowledge.SearchInput{Scope: testScope(), Actor: testActor(), Query: "review", IncludeSkills: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(draftSelections) != 0 {
		t.Fatalf("draft skill was applied: %#v", draftSelections)
	}
	if _, err := service.PromoteSkill(ctx, appknowledge.PromoteSkillInput{Scope: testScope(), SkillID: skill.ID, Reviewer: maestro.Actor{ID: "reviewer", Kind: maestro.ActorUser}}); err == nil {
		t.Fatal("promotion without evidence succeeded")
	}
	skill, err = service.CreateSkill(ctx, appknowledge.CreateSkillInput{Scope: testScope(), Name: "go-test", Instructions: "Run Go tests before merging", Permissions: []string{"project.read"}, Author: testActor(), Evidence: []coreknowledge.TestEvidence{{Reference: "run:test-1", Passed: true}}, Source: coreknowledge.SourceRepository, SourceReference: "repo:skills/go-test"})
	if err != nil {
		t.Fatal(err)
	}
	approved, err := service.PromoteSkill(ctx, appknowledge.PromoteSkillInput{Scope: testScope(), SkillID: skill.ID, Reviewer: maestro.Actor{ID: "reviewer", Kind: maestro.ActorUser}})
	if err != nil || approved.Status != coreknowledge.SkillApproved || approved.Reviewer == nil {
		t.Fatalf("approved skill = %#v, err = %v", approved, err)
	}
	selections, err := service.Search(ctx, appknowledge.SearchInput{Scope: testScope(), Actor: testActor(), Query: "tests", IncludeSkills: true})
	if err != nil || len(selections) != 1 || selections[0].Skill == nil || selections[0].Skill.ID != skill.ID {
		t.Fatalf("approved skill selection = %#v, err = %v", selections, err)
	}
	if _, err := service.RevokeSkill(ctx, appknowledge.RevokeSkillInput{Scope: testScope(), SkillID: skill.ID, Actor: maestro.Actor{ID: "reviewer", Kind: maestro.ActorUser}}); err != nil {
		t.Fatal(err)
	}
	selections, err = service.Search(ctx, appknowledge.SearchInput{Scope: testScope(), Actor: testActor(), Query: "tests", IncludeSkills: true})
	if err != nil || len(selections) != 0 {
		t.Fatalf("revoked skill selection = %#v, err = %v", selections, err)
	}
}

func TestUnavailableIndexReturnsNoInventedContext(t *testing.T) {
	ctx := context.Background()
	store, err := knowledgeadapter.Open(ctx, filepath.Join(t.TempDir(), "knowledge.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	service, err := appknowledge.NewService(store, unavailableIndex{}, allow{}, counterID(), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	selections, err := service.Search(ctx, appknowledge.SearchInput{Scope: testScope(), Actor: testActor(), Query: "anything"})
	if !errors.Is(err, coreknowledge.ErrIndexUnavailable) || selections != nil {
		t.Fatalf("unavailable index selections = %#v, err = %v", selections, err)
	}
}

type allow struct{}

func (allow) AuthorizeKnowledge(context.Context, maestro.Actor, coreknowledge.Item) error { return nil }
func (allow) AuthorizeSkill(context.Context, maestro.Actor, coreknowledge.Skill) error    { return nil }

type authorizer struct{ denied map[string]bool }

func (a *authorizer) AuthorizeKnowledge(_ context.Context, _ maestro.Actor, item coreknowledge.Item) error {
	if a.denied[item.ID] {
		return errors.New("denied")
	}
	return nil
}

func (*authorizer) AuthorizeSkill(context.Context, maestro.Actor, coreknowledge.Skill) error {
	return nil
}

type unavailableIndex struct{}

func (unavailableIndex) IndexKnowledge(context.Context, coreknowledge.Item) error {
	return errors.New("offline")
}
func (unavailableIndex) RemoveKnowledgeIndex(context.Context, coreworkspace.Context, string) error {
	return errors.New("offline")
}
func (unavailableIndex) IndexSkill(context.Context, coreknowledge.Skill) error {
	return errors.New("offline")
}
func (unavailableIndex) RemoveSkillIndex(context.Context, coreworkspace.Context, string) error {
	return errors.New("offline")
}
func (unavailableIndex) RebuildKnowledgeIndex(context.Context, coreworkspace.Context) error {
	return errors.New("offline")
}
func (unavailableIndex) SearchKnowledgeIndex(context.Context, ports.KnowledgeIndexQuery) ([]ports.KnowledgeMatch, error) {
	return nil, errors.New("offline")
}

func ingest(scope coreworkspace.Context, title, content string, source coreknowledge.SourceKind, reference string) appknowledge.IngestInput {
	return appknowledge.IngestInput{Scope: scope, Kind: coreknowledge.ItemDocument, Title: title, Content: content, Owner: testActor(), Source: source, SourceReference: reference}
}

func testScope() coreworkspace.Context {
	return coreworkspace.Context{WorkspaceID: coreworkspace.DefaultWorkspaceID}
}
func testActor() maestro.Actor { return maestro.Actor{ID: "owner", Kind: maestro.ActorUser} }

func counterID() appknowledge.IDGenerator {
	count := 0
	return func() string {
		count++
		return fmt.Sprintf("knowledge-%d", count)
	}
}
