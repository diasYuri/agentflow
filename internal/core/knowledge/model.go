package knowledge

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/diasYuri/agentflow/internal/core/maestro"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type ItemKind string

const (
	ItemMemory   ItemKind = "memory"
	ItemDocument ItemKind = "document"
	ItemWiki     ItemKind = "wiki"
	ItemDecision ItemKind = "decision"
)

type SourceKind string

const (
	SourceUser       SourceKind = "user"
	SourceRepository SourceKind = "repository"
	SourceInternal   SourceKind = "internal"
	SourceExternal   SourceKind = "external"
	SourceTool       SourceKind = "tool"
	SourceAgent      SourceKind = "agent"
)

type Classification string

const (
	ClassificationPublic       Classification = "public"
	ClassificationInternal     Classification = "internal"
	ClassificationConfidential Classification = "confidential"
	ClassificationRestricted   Classification = "restricted"
)

type Trust string

const (
	TrustTrusted   Trust = "trusted"
	TrustUntrusted Trust = "untrusted"
)

type Provenance struct {
	Source      SourceKind `json:"source"`
	Reference   string     `json:"reference"`
	ContentHash string     `json:"content_hash"`
	ObservedAt  time.Time  `json:"observed_at"`
}

func (p Provenance) Validate() error {
	if !p.Source.Valid() || strings.TrimSpace(p.Reference) == "" || strings.TrimSpace(p.ContentHash) == "" {
		return fmt.Errorf("provenance source, reference, and content hash are required")
	}
	if p.ObservedAt.IsZero() {
		return fmt.Errorf("provenance observed time is required")
	}
	return nil
}

func (s SourceKind) Valid() bool {
	switch s {
	case SourceUser, SourceRepository, SourceInternal, SourceExternal, SourceTool, SourceAgent:
		return true
	default:
		return false
	}
}

func (c Classification) Valid() bool {
	switch c {
	case ClassificationPublic, ClassificationInternal, ClassificationConfidential, ClassificationRestricted:
		return true
	default:
		return false
	}
}

func (t Trust) Valid() bool { return t == TrustTrusted || t == TrustUntrusted }

func DefaultTrust(source SourceKind) Trust {
	if source == SourceExternal || source == SourceTool || source == SourceAgent {
		return TrustUntrusted
	}
	return TrustTrusted
}

func ContentHash(content string) string {
	digest := sha256.Sum256([]byte(content))
	return hex.EncodeToString(digest[:])
}

type Role string

const (
	RoleReader   Role = "reader"
	RoleEditor   Role = "editor"
	RoleReviewer Role = "reviewer"
	RoleOwner    Role = "owner"
)

func (r Role) Valid() bool {
	return r == RoleReader || r == RoleEditor || r == RoleReviewer || r == RoleOwner
}

type Membership struct {
	Scope     coreworkspace.Context `json:"scope"`
	Principal string                `json:"principal"`
	Role      Role                  `json:"role"`
}

func (m Membership) Validate() error {
	if err := m.Scope.Normalize().Validate(); err != nil {
		return fmt.Errorf("invalid membership scope: %w", err)
	}
	if strings.TrimSpace(m.Principal) == "" || !m.Role.Valid() {
		return fmt.Errorf("membership principal and role are required")
	}
	return nil
}

type Item struct {
	ID             string                `json:"id"`
	Scope          coreworkspace.Context `json:"scope"`
	SessionID      string                `json:"session_id,omitempty"`
	TaskID         string                `json:"task_id,omitempty"`
	Kind           ItemKind              `json:"kind"`
	Title          string                `json:"title"`
	Content        string                `json:"content"`
	Classification Classification        `json:"classification"`
	Trust          Trust                 `json:"trust"`
	Owner          maestro.Actor         `json:"owner"`
	Provenance     Provenance            `json:"provenance"`
	ExpiresAt      time.Time             `json:"expires_at,omitempty"`
	CreatedAt      time.Time             `json:"created_at"`
	UpdatedAt      time.Time             `json:"updated_at"`
	Version        int64                 `json:"version"`
}

func (i Item) Validate() error {
	if strings.TrimSpace(i.ID) == "" || strings.TrimSpace(i.Title) == "" || strings.TrimSpace(i.Content) == "" {
		return fmt.Errorf("knowledge item id, title, and content are required")
	}
	if err := i.Scope.Normalize().Validate(); err != nil {
		return fmt.Errorf("invalid knowledge scope: %w", err)
	}
	if i.Kind != ItemMemory && i.Kind != ItemDocument && i.Kind != ItemWiki && i.Kind != ItemDecision {
		return fmt.Errorf("unsupported knowledge item kind %q", i.Kind)
	}
	if !i.Classification.Valid() || !i.Trust.Valid() {
		return fmt.Errorf("invalid knowledge classification or trust")
	}
	if err := i.Owner.Validate(); err != nil {
		return err
	}
	if err := i.Provenance.Validate(); err != nil {
		return err
	}
	if i.Provenance.ContentHash != ContentHash(i.Content) {
		return fmt.Errorf("knowledge content hash does not match content")
	}
	if i.ExpiresAt.IsZero() == false && !i.ExpiresAt.After(i.CreatedAt) {
		return fmt.Errorf("knowledge expiry must be after creation")
	}
	if i.CreatedAt.IsZero() || i.UpdatedAt.IsZero() || i.Version <= 0 {
		return fmt.Errorf("knowledge timestamps and version are required")
	}
	return nil
}

func (i Item) Expired(now time.Time) bool { return !i.ExpiresAt.IsZero() && !i.ExpiresAt.After(now) }

type SkillStatus string

const (
	SkillDraft    SkillStatus = "draft"
	SkillApproved SkillStatus = "approved"
	SkillRevoked  SkillStatus = "revoked"
	SkillArchived SkillStatus = "archived"
)

type TestEvidence struct {
	Reference string `json:"reference"`
	Passed    bool   `json:"passed"`
}

type Skill struct {
	ID             string                `json:"id"`
	Scope          coreworkspace.Context `json:"scope"`
	SessionID      string                `json:"session_id,omitempty"`
	TaskID         string                `json:"task_id,omitempty"`
	Name           string                `json:"name"`
	Instructions   string                `json:"instructions"`
	Permissions    []string              `json:"permissions,omitempty"`
	Classification Classification        `json:"classification"`
	Trust          Trust                 `json:"trust"`
	Author         maestro.Actor         `json:"author"`
	Reviewer       *maestro.Actor        `json:"reviewer,omitempty"`
	Evidence       []TestEvidence        `json:"evidence,omitempty"`
	Status         SkillStatus           `json:"status"`
	Provenance     Provenance            `json:"provenance"`
	CreatedAt      time.Time             `json:"created_at"`
	UpdatedAt      time.Time             `json:"updated_at"`
	Version        int64                 `json:"version"`
}

func (s Skill) Validate() error {
	if strings.TrimSpace(s.ID) == "" || strings.TrimSpace(s.Name) == "" || strings.TrimSpace(s.Instructions) == "" {
		return fmt.Errorf("skill id, name, and instructions are required")
	}
	if err := s.Scope.Normalize().Validate(); err != nil {
		return fmt.Errorf("invalid skill scope: %w", err)
	}
	if !s.Classification.Valid() || !s.Trust.Valid() || !s.Provenance.Source.Valid() {
		return fmt.Errorf("invalid skill classification, trust, or provenance")
	}
	if err := s.Author.Validate(); err != nil {
		return err
	}
	if err := s.Provenance.Validate(); err != nil {
		return err
	}
	if s.Provenance.ContentHash != ContentHash(s.Instructions) {
		return fmt.Errorf("skill content hash does not match instructions")
	}
	if s.Status != SkillDraft && s.Status != SkillApproved && s.Status != SkillRevoked && s.Status != SkillArchived {
		return fmt.Errorf("unsupported skill status %q", s.Status)
	}
	if s.CreatedAt.IsZero() || s.UpdatedAt.IsZero() || s.Version <= 0 {
		return fmt.Errorf("skill timestamps and version are required")
	}
	for _, permission := range s.Permissions {
		if strings.TrimSpace(permission) == "" {
			return fmt.Errorf("skill permission is required")
		}
	}
	for _, evidence := range s.Evidence {
		if strings.TrimSpace(evidence.Reference) == "" {
			return fmt.Errorf("skill evidence reference is required")
		}
	}
	if s.Status == SkillApproved {
		if s.Reviewer == nil {
			return fmt.Errorf("approved skill requires a reviewer")
		}
		if err := s.Reviewer.Validate(); err != nil {
			return err
		}
		if s.Reviewer.ID == s.Author.ID && s.Reviewer.Kind == s.Author.Kind {
			return fmt.Errorf("approved skill reviewer must differ from author")
		}
		if !s.HasPassingEvidence() {
			return fmt.Errorf("approved skill requires passing test evidence")
		}
	}
	return nil
}

func (s Skill) HasPassingEvidence() bool {
	for _, evidence := range s.Evidence {
		if evidence.Passed {
			return true
		}
	}
	return false
}

func (s Skill) AsItem() Item {
	return Item{ID: s.ID, Scope: s.Scope, SessionID: s.SessionID, TaskID: s.TaskID, Kind: ItemDocument, Title: s.Name, Content: s.Instructions, Classification: s.Classification, Trust: s.Trust, Owner: s.Author, Provenance: s.Provenance, CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt, Version: s.Version}
}
