package ports

import (
	"context"

	"github.com/diasYuri/agentflow/internal/core/knowledge"
	"github.com/diasYuri/agentflow/internal/core/maestro"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type KnowledgeFilter struct {
	SessionID string
	TaskID    string
	Kinds     []knowledge.ItemKind
}

type KnowledgeStore interface {
	CreateKnowledge(context.Context, knowledge.Item) error
	GetKnowledge(context.Context, coreworkspace.Context, string) (knowledge.Item, error)
	FindKnowledgeByProvenance(context.Context, coreworkspace.Context, string, string) (knowledge.Item, error)
	ListKnowledge(context.Context, coreworkspace.Context, KnowledgeFilter) ([]knowledge.Item, error)
	UpdateKnowledge(context.Context, knowledge.Item, int64) error
	RemoveKnowledge(context.Context, coreworkspace.Context, string) error
	CreateSkill(context.Context, knowledge.Skill) error
	GetSkill(context.Context, coreworkspace.Context, string) (knowledge.Skill, error)
	ListSkills(context.Context, coreworkspace.Context, KnowledgeFilter) ([]knowledge.Skill, error)
	UpdateSkill(context.Context, knowledge.Skill, int64) error
}

type KnowledgeIndexQuery struct {
	Scope        coreworkspace.Context
	Query        string
	SessionID    string
	TaskID       string
	Trust        []knowledge.Trust
	Kinds        []knowledge.ItemKind
	IncludeSkill bool
}

type KnowledgeMatch struct {
	ID      string
	IsSkill bool
	Score   float64
	Reason  string
}

type KnowledgeIndexer interface {
	IndexKnowledge(context.Context, knowledge.Item) error
	RemoveKnowledgeIndex(context.Context, coreworkspace.Context, string) error
	IndexSkill(context.Context, knowledge.Skill) error
	RemoveSkillIndex(context.Context, coreworkspace.Context, string) error
	RebuildKnowledgeIndex(context.Context, coreworkspace.Context) error
	SearchKnowledgeIndex(context.Context, KnowledgeIndexQuery) ([]KnowledgeMatch, error)
}

type KnowledgeAuthorizer interface {
	AuthorizeKnowledge(context.Context, maestro.Actor, knowledge.Item) error
	AuthorizeSkill(context.Context, maestro.Actor, knowledge.Skill) error
}

type KnowledgeMutationAuthorizer interface {
	AuthorizeKnowledgeWrite(context.Context, maestro.Actor, knowledge.Item) error
	AuthorizeSkillWrite(context.Context, maestro.Actor, knowledge.Skill) error
	AuthorizeSkillReview(context.Context, maestro.Actor, knowledge.Skill) error
	AuthorizeKnowledgeMembership(context.Context, maestro.Actor, coreworkspace.Context) error
}

type KnowledgeMembershipStore interface {
	GrantKnowledgeRole(context.Context, knowledge.Membership) error
	RevokeKnowledgeRole(context.Context, coreworkspace.Context, string) error
	ListKnowledgeRoles(context.Context, coreworkspace.Context) ([]knowledge.Membership, error)
}

type EmbeddingProvider interface {
	Embed(context.Context, []string) ([][]float32, error)
}

type KnowledgeVector struct {
	ID          string
	IsSkill     bool
	Scope       coreworkspace.Context
	ContentHash string
	Model       string
	Values      []float32
}

type KnowledgeVectorStore interface {
	SaveKnowledgeVector(context.Context, KnowledgeVector) error
	RemoveKnowledgeVector(context.Context, coreworkspace.Context, string, bool) error
	ListKnowledgeVectors(context.Context, coreworkspace.Context, bool) ([]KnowledgeVector, error)
}

type AgentKnowledgeRequest struct {
	Scope       coreworkspace.Context
	Actor       maestro.Actor
	RunID       string
	NodeID      string
	Query       string
	WriteAccess bool
}

type AgentKnowledgeItem struct {
	Reference  string
	Content    string
	Trust      knowledge.Trust
	Provenance string
	Score      float64
}

type AgentKnowledgeRetriever interface {
	RetrieveAgentKnowledge(context.Context, AgentKnowledgeRequest) ([]AgentKnowledgeItem, bool, string, error)
	StoreAgentMemory(context.Context, AgentKnowledgeRequest, string) error
}
