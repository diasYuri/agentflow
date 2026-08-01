package runtime

import (
	"context"
	"fmt"

	appknowledge "github.com/diasYuri/agentflow/internal/app/knowledge"
	coreknowledge "github.com/diasYuri/agentflow/internal/core/knowledge"
	"github.com/diasYuri/agentflow/internal/core/ports"
)

type Context struct{ Service *appknowledge.Service }

func (c Context) RetrieveAgentKnowledge(ctx context.Context, request ports.AgentKnowledgeRequest) ([]ports.AgentKnowledgeItem, bool, string, error) {
	if c.Service == nil {
		return nil, false, "", fmt.Errorf("knowledge service is required")
	}
	values, err := c.Service.Search(ctx, appknowledge.SearchInput{Scope: request.Scope, Actor: request.Actor, SessionID: request.RunID, Query: request.Query, IncludeUntrusted: true, IncludeSkills: true, Limit: 20})
	if err != nil {
		return nil, false, "", err
	}
	items := make([]ports.AgentKnowledgeItem, 0, len(values))
	degraded, reason := false, ""
	for _, value := range values {
		degraded, reason = value.Degraded, value.DegradedReason
		if value.Item != nil {
			items = append(items, ports.AgentKnowledgeItem{Reference: "knowledge:" + value.Item.ID, Content: value.Item.Content, Trust: value.Item.Trust, Provenance: value.Item.Provenance.Reference, Score: value.Score})
		}
		if value.Skill != nil && value.Skill.Trust == coreknowledge.TrustTrusted {
			items = append(items, ports.AgentKnowledgeItem{Reference: "skill:" + value.Skill.ID, Content: value.Skill.Instructions, Trust: value.Skill.Trust, Provenance: value.Skill.Provenance.Reference, Score: value.Score})
		}
	}
	return items, degraded, reason, nil
}

func (c Context) StoreAgentMemory(ctx context.Context, request ports.AgentKnowledgeRequest, content string) error {
	if c.Service == nil || content == "" {
		return nil
	}
	_, err := c.Service.Ingest(ctx, appknowledge.IngestInput{Scope: request.Scope, SessionID: request.RunID, Kind: coreknowledge.ItemMemory, Title: "Agent output " + request.NodeID, Content: content, Classification: coreknowledge.ClassificationInternal, Owner: request.Actor, Source: coreknowledge.SourceAgent, SourceReference: "run:" + request.RunID + ":node:" + request.NodeID})
	return err
}
