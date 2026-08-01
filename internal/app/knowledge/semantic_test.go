package knowledge

import (
	"context"
	"testing"

	"github.com/diasYuri/agentflow/internal/core/maestro"
	"github.com/diasYuri/agentflow/internal/core/ports"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type fixedEmbeddings struct{}

func (fixedEmbeddings) Embed(context.Context, []string) ([][]float32, error) {
	return [][]float32{{1, 0}}, nil
}

type fixedVectors struct{}

func (fixedVectors) SaveKnowledgeVector(context.Context, ports.KnowledgeVector) error { return nil }
func (fixedVectors) RemoveKnowledgeVector(context.Context, coreworkspace.Context, string, bool) error {
	return nil
}
func (fixedVectors) ListKnowledgeVectors(_ context.Context, scope coreworkspace.Context, skill bool) ([]ports.KnowledgeVector, error) {
	if skill {
		return nil, nil
	}
	return []ports.KnowledgeVector{{ID: "low", Scope: scope, Values: []float32{0.1, 1}}, {ID: "high", Scope: scope, Values: []float32{1, 0}}}, nil
}

func TestSemanticMatchesSortBySimilarity(t *testing.T) {
	service := &ContextService{embeddings: fixedEmbeddings{}, vectors: fixedVectors{}}
	matches, degraded, errReason := service.semanticMatches(context.Background(), SearchInput{Scope: coreworkspace.Context{}, Actor: maestro.Actor{ID: "actor", Kind: maestro.ActorUser}, Query: "query"})
	if degraded || errReason != "" || len(matches) != 2 || matches[0].ID != "high" || matches[0].Score <= matches[1].Score {
		t.Fatalf("semantic matches = %#v, degraded = %v, reason = %q", matches, degraded, errReason)
	}
}
