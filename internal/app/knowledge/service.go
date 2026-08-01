package knowledge

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	coreknowledge "github.com/diasYuri/agentflow/internal/core/knowledge"
	"github.com/diasYuri/agentflow/internal/core/maestro"
	"github.com/diasYuri/agentflow/internal/core/ports"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type IDGenerator func() string
type Clock func() time.Time

type ContextService struct {
	store      ports.KnowledgeStore
	index      ports.KnowledgeIndexer
	authorizer ports.KnowledgeAuthorizer
	newID      IDGenerator
	now        Clock
}

func NewContextService(store ports.KnowledgeStore, index ports.KnowledgeIndexer, authorizer ports.KnowledgeAuthorizer, newID IDGenerator, now Clock) (*ContextService, error) {
	if store == nil || index == nil || authorizer == nil || newID == nil {
		return nil, fmt.Errorf("knowledge store, index, authorizer, and id generator are required")
	}
	if now == nil {
		now = time.Now
	}
	return &ContextService{store: store, index: index, authorizer: authorizer, newID: newID, now: now}, nil
}

type Service = ContextService

func NewService(store ports.KnowledgeStore, index ports.KnowledgeIndexer, authorizer ports.KnowledgeAuthorizer, newID IDGenerator, now Clock) (*ContextService, error) {
	return NewContextService(store, index, authorizer, newID, now)
}

type IngestInput struct {
	Scope           coreworkspace.Context
	SessionID       string
	TaskID          string
	Kind            coreknowledge.ItemKind
	Title           string
	Content         string
	Classification  coreknowledge.Classification
	Trust           coreknowledge.Trust
	Owner           maestro.Actor
	Source          coreknowledge.SourceKind
	SourceReference string
	ExpiresAt       time.Time
}

type IngestResult struct {
	Item         coreknowledge.Item
	Deduplicated bool
}

func (s *ContextService) Ingest(ctx context.Context, input IngestInput) (IngestResult, error) {
	now := s.now().UTC()
	item := coreknowledge.Item{
		ID: s.newID(), Scope: input.Scope.Normalize(), SessionID: strings.TrimSpace(input.SessionID), TaskID: strings.TrimSpace(input.TaskID),
		Kind: input.Kind, Title: strings.TrimSpace(input.Title), Content: input.Content, Classification: input.Classification, Trust: input.Trust, Owner: input.Owner,
		Provenance: coreknowledge.Provenance{Source: input.Source, Reference: strings.TrimSpace(input.SourceReference), ContentHash: coreknowledge.ContentHash(input.Content), ObservedAt: now},
		ExpiresAt:  input.ExpiresAt.UTC(), CreatedAt: now, UpdatedAt: now, Version: 1,
	}
	if item.Classification == "" {
		item.Classification = coreknowledge.ClassificationInternal
	}
	if item.Trust == "" {
		item.Trust = coreknowledge.DefaultTrust(item.Provenance.Source)
	}
	if err := item.Validate(); err != nil {
		return IngestResult{}, err
	}
	existing, err := s.store.FindKnowledgeByProvenance(ctx, item.Scope, item.Provenance.Reference, item.Provenance.ContentHash)
	if err == nil {
		return IngestResult{Item: existing, Deduplicated: true}, nil
	}
	if !errors.Is(err, coreknowledge.ErrNotFound) {
		return IngestResult{}, fmt.Errorf("find duplicate knowledge: %w", err)
	}
	if err := s.store.CreateKnowledge(ctx, item); err != nil {
		return IngestResult{}, fmt.Errorf("store knowledge: %w", err)
	}
	if err := s.index.IndexKnowledge(ctx, item); err != nil {
		return IngestResult{Item: item}, fmt.Errorf("index knowledge: %w", coreknowledge.ErrIndexUnavailable)
	}
	return IngestResult{Item: item}, nil
}

type CreateSkillInput struct {
	Scope           coreworkspace.Context
	SessionID       string
	TaskID          string
	Name            string
	Instructions    string
	Permissions     []string
	Classification  coreknowledge.Classification
	Trust           coreknowledge.Trust
	Author          maestro.Actor
	Evidence        []coreknowledge.TestEvidence
	Source          coreknowledge.SourceKind
	SourceReference string
}

func (s *ContextService) CreateSkill(ctx context.Context, input CreateSkillInput) (coreknowledge.Skill, error) {
	now := s.now().UTC()
	skill := coreknowledge.Skill{
		ID: s.newID(), Scope: input.Scope.Normalize(), SessionID: strings.TrimSpace(input.SessionID), TaskID: strings.TrimSpace(input.TaskID),
		Name: strings.TrimSpace(input.Name), Instructions: input.Instructions, Permissions: append([]string(nil), input.Permissions...), Classification: input.Classification, Trust: input.Trust,
		Author: input.Author, Evidence: append([]coreknowledge.TestEvidence(nil), input.Evidence...), Status: coreknowledge.SkillDraft,
		Provenance: coreknowledge.Provenance{Source: input.Source, Reference: strings.TrimSpace(input.SourceReference), ContentHash: coreknowledge.ContentHash(input.Instructions), ObservedAt: now},
		CreatedAt:  now, UpdatedAt: now, Version: 1,
	}
	if skill.Classification == "" {
		skill.Classification = coreknowledge.ClassificationInternal
	}
	if skill.Trust == "" {
		skill.Trust = coreknowledge.DefaultTrust(skill.Provenance.Source)
	}
	if err := skill.Validate(); err != nil {
		return coreknowledge.Skill{}, err
	}
	if err := s.store.CreateSkill(ctx, skill); err != nil {
		return coreknowledge.Skill{}, fmt.Errorf("store skill: %w", err)
	}
	return skill, nil
}

type PromoteSkillInput struct {
	Scope    coreworkspace.Context
	SkillID  string
	Reviewer maestro.Actor
}

func (s *ContextService) PromoteSkill(ctx context.Context, input PromoteSkillInput) (coreknowledge.Skill, error) {
	skill, err := s.store.GetSkill(ctx, input.Scope.Normalize(), strings.TrimSpace(input.SkillID))
	if err != nil {
		return coreknowledge.Skill{}, err
	}
	if skill.Status != coreknowledge.SkillDraft {
		return coreknowledge.Skill{}, coreknowledge.ErrSkillNotApproved
	}
	if err := input.Reviewer.Validate(); err != nil {
		return coreknowledge.Skill{}, err
	}
	if !skill.HasPassingEvidence() {
		return coreknowledge.Skill{}, fmt.Errorf("promote skill: passing test evidence is required")
	}
	skill.Status, skill.Reviewer, skill.UpdatedAt, skill.Version = coreknowledge.SkillApproved, &input.Reviewer, s.now().UTC(), skill.Version+1
	if err := skill.Validate(); err != nil {
		return coreknowledge.Skill{}, err
	}
	if err := s.store.UpdateSkill(ctx, skill, skill.Version-1); err != nil {
		return coreknowledge.Skill{}, err
	}
	if err := s.index.IndexSkill(ctx, skill); err != nil {
		return skill, fmt.Errorf("index promoted skill: %w", coreknowledge.ErrIndexUnavailable)
	}
	return skill, nil
}

type RevokeSkillInput struct {
	Scope   coreworkspace.Context
	SkillID string
}

func (s *ContextService) RevokeSkill(ctx context.Context, input RevokeSkillInput) (coreknowledge.Skill, error) {
	skill, err := s.store.GetSkill(ctx, input.Scope.Normalize(), strings.TrimSpace(input.SkillID))
	if err != nil {
		return coreknowledge.Skill{}, err
	}
	if skill.Status == coreknowledge.SkillRevoked || skill.Status == coreknowledge.SkillArchived {
		return coreknowledge.Skill{}, coreknowledge.ErrSkillAlreadyFinal
	}
	skill.Status, skill.UpdatedAt, skill.Version = coreknowledge.SkillRevoked, s.now().UTC(), skill.Version+1
	if err := s.store.UpdateSkill(ctx, skill, skill.Version-1); err != nil {
		return coreknowledge.Skill{}, err
	}
	if err := s.index.RemoveSkillIndex(ctx, skill.Scope, skill.ID); err != nil {
		return skill, fmt.Errorf("remove revoked skill from index: %w", coreknowledge.ErrIndexUnavailable)
	}
	return skill, nil
}

func (s *ContextService) Remove(ctx context.Context, scope coreworkspace.Context, id string) (coreknowledge.Item, error) {
	scope = scope.Normalize()
	item, err := s.store.GetKnowledge(ctx, scope, strings.TrimSpace(id))
	if err != nil {
		return coreknowledge.Item{}, err
	}
	if err := s.store.RemoveKnowledge(ctx, scope, strings.TrimSpace(id)); err != nil {
		return coreknowledge.Item{}, err
	}
	if err := s.index.RemoveKnowledgeIndex(ctx, scope, strings.TrimSpace(id)); err != nil {
		return item, fmt.Errorf("remove knowledge from index: %w", coreknowledge.ErrIndexUnavailable)
	}
	return item, nil
}

type ListInput struct {
	Scope  coreworkspace.Context
	Actor  maestro.Actor
	Filter ports.KnowledgeFilter
}

func (s *ContextService) List(ctx context.Context, input ListInput) ([]coreknowledge.Item, error) {
	if err := input.Scope.Normalize().Validate(); err != nil {
		return nil, fmt.Errorf("invalid knowledge scope: %w", err)
	}
	if err := input.Actor.Validate(); err != nil {
		return nil, err
	}
	items, err := s.store.ListKnowledge(ctx, input.Scope.Normalize(), input.Filter)
	if err != nil {
		return nil, err
	}
	visible := make([]coreknowledge.Item, 0, len(items))
	for _, item := range items {
		if item.Expired(s.now().UTC()) || s.authorizer.AuthorizeKnowledge(ctx, input.Actor, item) != nil {
			continue
		}
		visible = append(visible, item)
	}
	return visible, nil
}

func (s *ContextService) ListSkills(ctx context.Context, input ListInput) ([]coreknowledge.Skill, error) {
	if err := input.Scope.Normalize().Validate(); err != nil {
		return nil, fmt.Errorf("invalid knowledge scope: %w", err)
	}
	if err := input.Actor.Validate(); err != nil {
		return nil, err
	}
	skills, err := s.store.ListSkills(ctx, input.Scope.Normalize(), input.Filter)
	if err != nil {
		return nil, err
	}
	visible := make([]coreknowledge.Skill, 0, len(skills))
	for _, skill := range skills {
		if s.authorizer.AuthorizeSkill(ctx, input.Actor, skill) == nil {
			visible = append(visible, skill)
		}
	}
	return visible, nil
}

func (s *ContextService) PurgeExpired(ctx context.Context, scope coreworkspace.Context) ([]coreknowledge.Item, error) {
	scope = scope.Normalize()
	if err := scope.Validate(); err != nil {
		return nil, fmt.Errorf("invalid knowledge scope: %w", err)
	}
	items, err := s.store.ListKnowledge(ctx, scope, ports.KnowledgeFilter{})
	if err != nil {
		return nil, err
	}
	removed := []coreknowledge.Item{}
	for _, item := range items {
		if !item.Expired(s.now().UTC()) {
			continue
		}
		if err := s.store.RemoveKnowledge(ctx, scope, item.ID); err != nil {
			return removed, err
		}
		if err := s.index.RemoveKnowledgeIndex(ctx, scope, item.ID); err != nil {
			return removed, fmt.Errorf("remove expired knowledge from index: %w", coreknowledge.ErrIndexUnavailable)
		}
		removed = append(removed, item)
	}
	return removed, nil
}

type SearchInput struct {
	Scope            coreworkspace.Context
	Actor            maestro.Actor
	SessionID        string
	TaskID           string
	Query            string
	Limit            int
	IncludeUntrusted bool
	IncludeSkills    bool
	Kinds            []coreknowledge.ItemKind
}

type Selection struct {
	Item   *coreknowledge.Item  `json:"item,omitempty"`
	Skill  *coreknowledge.Skill `json:"skill,omitempty"`
	Score  float64              `json:"score"`
	Reason string               `json:"reason"`
}

func (s Selection) Content() string {
	if s.Item != nil {
		return s.Item.Content
	}
	if s.Skill != nil {
		return s.Skill.Instructions
	}
	return ""
}

func (s *ContextService) Search(ctx context.Context, input SearchInput) ([]Selection, error) {
	if err := input.Scope.Normalize().Validate(); err != nil {
		return nil, fmt.Errorf("invalid knowledge scope: %w", err)
	}
	if err := input.Actor.Validate(); err != nil {
		return nil, err
	}
	if input.Limit <= 0 {
		input.Limit = 10
	}
	trust := []coreknowledge.Trust{coreknowledge.TrustTrusted}
	if input.IncludeUntrusted {
		trust = append(trust, coreknowledge.TrustUntrusted)
	}
	matches, err := s.index.SearchKnowledgeIndex(ctx, ports.KnowledgeIndexQuery{Scope: input.Scope.Normalize(), Query: strings.TrimSpace(input.Query), SessionID: strings.TrimSpace(input.SessionID), TaskID: strings.TrimSpace(input.TaskID), Trust: trust, Kinds: input.Kinds, IncludeSkill: input.IncludeSkills})
	if err != nil {
		return nil, fmt.Errorf("search knowledge index: %w", coreknowledge.ErrIndexUnavailable)
	}
	selections := make([]Selection, 0, len(matches))
	for _, match := range matches {
		selection, ok, err := s.authorizedSelection(ctx, input, match, trust)
		if err != nil {
			return nil, err
		}
		if ok {
			selections = append(selections, selection)
		}
	}
	sort.SliceStable(selections, func(i, j int) bool {
		if selections[i].Score != selections[j].Score {
			return selections[i].Score > selections[j].Score
		}
		return selections[i].Reason < selections[j].Reason
	})
	if len(selections) > input.Limit {
		selections = selections[:input.Limit]
	}
	return selections, nil
}

func (s *ContextService) authorizedSelection(ctx context.Context, input SearchInput, match ports.KnowledgeMatch, trust []coreknowledge.Trust) (Selection, bool, error) {
	if match.IsSkill {
		if !input.IncludeSkills {
			return Selection{}, false, nil
		}
		skill, err := s.store.GetSkill(ctx, input.Scope.Normalize(), match.ID)
		if errors.Is(err, coreknowledge.ErrNotFound) {
			return Selection{}, false, nil
		}
		if err != nil {
			return Selection{}, false, err
		}
		if skill.Status != coreknowledge.SkillApproved || !includesTrust(trust, skill.Trust) || !matchesSession(skill.SessionID, input.SessionID) || !matchesSession(skill.TaskID, input.TaskID) {
			return Selection{}, false, nil
		}
		if err := s.authorizer.AuthorizeSkill(ctx, input.Actor, skill); err != nil {
			return Selection{}, false, nil
		}
		return Selection{Skill: &skill, Score: match.Score, Reason: match.Reason}, true, nil
	}
	item, err := s.store.GetKnowledge(ctx, input.Scope.Normalize(), match.ID)
	if errors.Is(err, coreknowledge.ErrNotFound) {
		return Selection{}, false, nil
	}
	if err != nil {
		return Selection{}, false, err
	}
	if item.Expired(s.now().UTC()) || !includesTrust(trust, item.Trust) || !matchesSession(item.SessionID, input.SessionID) || !matchesSession(item.TaskID, input.TaskID) || !matchesKind(input.Kinds, item.Kind) {
		return Selection{}, false, nil
	}
	if err := s.authorizer.AuthorizeKnowledge(ctx, input.Actor, item); err != nil {
		return Selection{}, false, nil
	}
	return Selection{Item: &item, Score: match.Score, Reason: match.Reason}, true, nil
}

func matchesSession(value, requested string) bool {
	return value == "" || value == strings.TrimSpace(requested)
}

func matchesKind(kinds []coreknowledge.ItemKind, kind coreknowledge.ItemKind) bool {
	return len(kinds) == 0 || containsKind(kinds, kind)
}

func includesTrust(values []coreknowledge.Trust, value coreknowledge.Trust) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

func containsKind(values []coreknowledge.ItemKind, value coreknowledge.ItemKind) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

func (s *ContextService) RebuildIndex(ctx context.Context, scope coreworkspace.Context) error {
	if err := s.index.RebuildKnowledgeIndex(ctx, scope.Normalize()); err != nil {
		return fmt.Errorf("rebuild knowledge index: %w", coreknowledge.ErrIndexUnavailable)
	}
	return nil
}
