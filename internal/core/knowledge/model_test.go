package knowledge_test

import (
	"strings"
	"testing"
	"time"

	"github.com/diasYuri/agentflow/internal/core/knowledge"
	"github.com/diasYuri/agentflow/internal/core/maestro"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

func TestItemValidatesHashAndExpiry(t *testing.T) {
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	item := testItem(now)
	if err := item.Validate(); err != nil {
		t.Fatalf("validate item: %v", err)
	}
	item.Provenance.ContentHash = "incorrect"
	if err := item.Validate(); err == nil || !strings.Contains(err.Error(), "hash") {
		t.Fatalf("invalid hash error = %v", err)
	}
	item = testItem(now)
	item.ExpiresAt = now
	if err := item.Validate(); err == nil || !strings.Contains(err.Error(), "expiry") {
		t.Fatalf("invalid expiry error = %v", err)
	}
}

func TestExternalSourcesDefaultToUntrusted(t *testing.T) {
	if trust := knowledge.DefaultTrust(knowledge.SourceExternal); trust != knowledge.TrustUntrusted {
		t.Fatalf("external trust = %q", trust)
	}
	if trust := knowledge.DefaultTrust(knowledge.SourceTool); trust != knowledge.TrustUntrusted {
		t.Fatalf("tool trust = %q", trust)
	}
	if trust := knowledge.DefaultTrust(knowledge.SourceRepository); trust != knowledge.TrustTrusted {
		t.Fatalf("repository trust = %q", trust)
	}
}

func TestApprovedSkillRequiresReviewerAndPassingEvidence(t *testing.T) {
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	skill := knowledge.Skill{ID: "skill-1", Scope: scope(), Name: "review", Instructions: "Review changes", Classification: knowledge.ClassificationInternal, Trust: knowledge.TrustTrusted, Author: actor("author"), Status: knowledge.SkillApproved, Provenance: knowledge.Provenance{Source: knowledge.SourceRepository, Reference: "repo:skill", ContentHash: knowledge.ContentHash("Review changes"), ObservedAt: now}, CreatedAt: now, UpdatedAt: now, Version: 1}
	if err := skill.Validate(); err == nil || !strings.Contains(err.Error(), "reviewer") {
		t.Fatalf("missing reviewer error = %v", err)
	}
	reviewer := actor("reviewer")
	skill.Reviewer, skill.Evidence = &reviewer, []knowledge.TestEvidence{{Reference: "run:test", Passed: true}}
	if err := skill.Validate(); err != nil {
		t.Fatalf("validate approved skill: %v", err)
	}
}

func testItem(now time.Time) knowledge.Item {
	content := "Document body"
	return knowledge.Item{ID: "item-1", Scope: scope(), Kind: knowledge.ItemDocument, Title: "Document", Content: content, Classification: knowledge.ClassificationInternal, Trust: knowledge.TrustTrusted, Owner: actor("owner"), Provenance: knowledge.Provenance{Source: knowledge.SourceRepository, Reference: "repo:doc", ContentHash: knowledge.ContentHash(content), ObservedAt: now}, CreatedAt: now, UpdatedAt: now, Version: 1}
}

func scope() coreworkspace.Context {
	return coreworkspace.Context{WorkspaceID: coreworkspace.DefaultWorkspaceID}
}

func actor(id string) maestro.Actor { return maestro.Actor{ID: id, Kind: maestro.ActorUser} }
