package maestro

import (
	"context"
	"fmt"
	"strings"

	appknowledge "github.com/diasYuri/agentflow/internal/app/knowledge"
	coreknowledge "github.com/diasYuri/agentflow/internal/core/knowledge"
	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	"github.com/diasYuri/agentflow/internal/core/ports"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type ContextKnowledge struct{ Service *appknowledge.Service }

func (k ContextKnowledge) Retrieve(ctx context.Context, request ports.ContextRequest) ([]coremaestro.ContextItem, error) {
	if k.Service == nil {
		return nil, fmt.Errorf("knowledge service is required")
	}
	selections, err := k.Service.Search(ctx, appknowledge.SearchInput{
		Scope: request.Scope, Actor: request.Objective.Actor, SessionID: request.Session.ID, TaskID: request.Objective.ID,
		Query: request.TurnInput, Limit: 20, IncludeUntrusted: true, IncludeSkills: true,
	})
	if err != nil {
		return nil, err
	}
	items := make([]coremaestro.ContextItem, 0, len(selections))
	for _, selection := range selections {
		if selection.Item != nil {
			items = append(items, contextItem("knowledge", selection.Item.ID, selection.Item.Scope, selection.Item.Trust, selection.Item.Provenance.Reference, selection.Score, selection.Content()))
			continue
		}
		if selection.Skill != nil {
			items = append(items, contextItem("skill", selection.Skill.ID, selection.Skill.Scope, selection.Skill.Trust, selection.Skill.Provenance.Reference, selection.Score, selection.Content()))
		}
	}
	return items, nil
}

func contextItem(kind, id string, scope coreworkspace.Context, trust coreknowledge.Trust, provenance string, score float64, content string) coremaestro.ContextItem {
	return coremaestro.ContextItem{Reference: kind + ":" + id, Scope: scope, Origin: coremaestro.ContextOriginKnowledge, Trust: contextTrust(trust), Provenance: provenance, Inclusion: coremaestro.ContextPreferred, Priority: priority(score), Tokens: tokenCount(content), Content: content}
}

func contextTrust(trust coreknowledge.Trust) coremaestro.ContextTrust {
	if trust == coreknowledge.TrustUntrusted {
		return coremaestro.ContextUntrusted
	}
	return coremaestro.ContextTrusted
}

func priority(score float64) int {
	if score <= 0 {
		return 1
	}
	return int(score * 1000)
}

func tokenCount(value string) int {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	return (len([]rune(value)) + 3) / 4
}
