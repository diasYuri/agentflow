package maestro

import (
	"fmt"
	"sort"
	"strings"
	"time"

	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type HarnessSessionStatus string

const (
	HarnessSessionOpen   HarnessSessionStatus = "open"
	HarnessSessionClosed HarnessSessionStatus = "closed"
)

type ContextTrust string

const (
	ContextTrusted   ContextTrust = "trusted"
	ContextUntrusted ContextTrust = "untrusted"
)

type ContextInclusion string

const (
	ContextRequired  ContextInclusion = "required"
	ContextPreferred ContextInclusion = "preferred"
)

type ContextOrigin string

const (
	ContextOriginObjective ContextOrigin = "objective"
	ContextOriginHistory   ContextOrigin = "history"
	ContextOriginKnowledge ContextOrigin = "knowledge"
	ContextOriginUser      ContextOrigin = "user"
)

type ContextItem struct {
	Reference  string                `json:"reference"`
	Scope      coreworkspace.Context `json:"scope"`
	Origin     ContextOrigin         `json:"origin"`
	Trust      ContextTrust          `json:"trust"`
	Inclusion  ContextInclusion      `json:"inclusion"`
	Priority   int                   `json:"priority"`
	Tokens     int                   `json:"tokens"`
	Provenance string                `json:"provenance,omitempty"`
	Content    string                `json:"-"`
}

func (c ContextItem) Validate() error {
	if strings.TrimSpace(c.Reference) == "" {
		return fmt.Errorf("context reference is required")
	}
	if err := c.Scope.Normalize().Validate(); err != nil {
		return fmt.Errorf("invalid context scope: %w", err)
	}
	if c.Origin != ContextOriginObjective && c.Origin != ContextOriginHistory && c.Origin != ContextOriginKnowledge && c.Origin != ContextOriginUser {
		return fmt.Errorf("unsupported context origin %q", c.Origin)
	}
	if c.Trust != ContextTrusted && c.Trust != ContextUntrusted {
		return fmt.Errorf("unsupported context trust %q", c.Trust)
	}
	if c.Inclusion != ContextRequired && c.Inclusion != ContextPreferred {
		return fmt.Errorf("unsupported context inclusion %q", c.Inclusion)
	}
	if c.Tokens < 0 {
		return fmt.Errorf("context tokens cannot be negative")
	}
	return nil
}

type ContextReference struct {
	Reference  string        `json:"reference"`
	Origin     ContextOrigin `json:"origin"`
	Trust      ContextTrust  `json:"trust"`
	Provenance string        `json:"provenance,omitempty"`
}

type ContextBundle struct {
	BudgetTokens int                `json:"budget_tokens"`
	UsedTokens   int                `json:"used_tokens"`
	Items        []ContextItem      `json:"items"`
	References   []ContextReference `json:"references"`
}

func BuildContextBundle(scope coreworkspace.Context, budget int, items []ContextItem) (ContextBundle, error) {
	scope = scope.Normalize()
	if err := scope.Validate(); err != nil {
		return ContextBundle{}, fmt.Errorf("invalid context scope: %w", err)
	}
	if budget < 0 {
		return ContextBundle{}, fmt.Errorf("context budget cannot be negative")
	}
	filtered := make([]ContextItem, 0, len(items))
	for _, item := range items {
		item.Scope = item.Scope.Normalize()
		if err := item.Validate(); err != nil {
			return ContextBundle{}, err
		}
		if !sameContextScope(item.Scope, scope) {
			continue
		}
		filtered = append(filtered, item)
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		if filtered[i].Inclusion != filtered[j].Inclusion {
			return filtered[i].Inclusion == ContextRequired
		}
		if filtered[i].Priority != filtered[j].Priority {
			return filtered[i].Priority > filtered[j].Priority
		}
		return filtered[i].Reference < filtered[j].Reference
	})
	bundle := ContextBundle{BudgetTokens: budget}
	for _, item := range filtered {
		if item.Tokens > budget-bundle.UsedTokens {
			continue
		}
		bundle.Items = append(bundle.Items, item)
		bundle.References = append(bundle.References, ContextReference{Reference: item.Reference, Origin: item.Origin, Trust: item.Trust, Provenance: item.Provenance})
		bundle.UsedTokens += item.Tokens
	}
	return bundle, nil
}

func sameContextScope(left, right coreworkspace.Context) bool {
	left, right = left.Normalize(), right.Normalize()
	if left.WorkspaceID != right.WorkspaceID || left.ProjectID != right.ProjectID {
		return false
	}
	if left.ProjectID == "" && left.ProjectName != right.ProjectName {
		return false
	}
	return true
}

type ProviderSessionReference struct {
	Provider  string    `json:"provider"`
	Model     string    `json:"model,omitempty"`
	NativeID  string    `json:"native_id"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type HarnessSession struct {
	ID               string                     `json:"id"`
	Scope            coreworkspace.Context      `json:"scope"`
	Actor            Actor                      `json:"actor"`
	ObjectiveID      string                     `json:"objective_id"`
	ParentSessionID  string                     `json:"parent_session_id,omitempty"`
	RootSessionID    string                     `json:"root_session_id,omitempty"`
	Depth            int                        `json:"depth,omitempty"`
	Limits           SessionLimits              `json:"limits,omitempty"`
	Status           HarnessSessionStatus       `json:"status"`
	ProviderSessions []ProviderSessionReference `json:"provider_sessions,omitempty"`
	CreatedAt        time.Time                  `json:"created_at"`
	UpdatedAt        time.Time                  `json:"updated_at"`
	Version          int64                      `json:"version"`
}

type SessionLimits struct {
	MaxDepth    int `json:"max_depth,omitempty"`
	MaxTurns    int `json:"max_turns,omitempty"`
	TokenBudget int `json:"token_budget,omitempty"`
}

func (l SessionLimits) Validate() error {
	if l.MaxDepth < 0 || l.MaxTurns < 0 || l.TokenBudget < 0 {
		return fmt.Errorf("session limits cannot be negative")
	}
	return nil
}

func (s HarnessSession) Validate() error {
	if strings.TrimSpace(s.ID) == "" || strings.TrimSpace(s.ObjectiveID) == "" {
		return fmt.Errorf("harness session id and objective id are required")
	}
	if err := s.Scope.Normalize().Validate(); err != nil {
		return fmt.Errorf("invalid harness session scope: %w", err)
	}
	if err := s.Actor.Validate(); err != nil {
		return err
	}
	if s.Status != HarnessSessionOpen && s.Status != HarnessSessionClosed {
		return fmt.Errorf("unsupported harness session status %q", s.Status)
	}
	if s.Version <= 0 {
		return fmt.Errorf("harness session version must be positive")
	}
	if s.Depth < 0 {
		return fmt.Errorf("harness session depth cannot be negative")
	}
	if s.ParentSessionID == "" && s.Depth != 0 {
		return fmt.Errorf("root harness session depth must be zero")
	}
	if s.ParentSessionID != "" && s.RootSessionID == "" {
		return fmt.Errorf("child harness session root id is required")
	}
	if err := s.Limits.Validate(); err != nil {
		return err
	}
	seen := map[string]struct{}{}
	for _, binding := range s.ProviderSessions {
		if strings.TrimSpace(binding.Provider) == "" || strings.TrimSpace(binding.NativeID) == "" {
			return fmt.Errorf("provider session provider and native id are required")
		}
		if _, ok := seen[binding.Provider]; ok {
			return fmt.Errorf("duplicate provider session for %q", binding.Provider)
		}
		seen[binding.Provider] = struct{}{}
	}
	return nil
}

func (s HarnessSession) ProviderSession(provider string) (ProviderSessionReference, bool) {
	for _, binding := range s.ProviderSessions {
		if binding.Provider == provider {
			return binding, true
		}
	}
	return ProviderSessionReference{}, false
}

type HarnessTurnStatus string

const (
	HarnessTurnRunning   HarnessTurnStatus = "running"
	HarnessTurnCompleted HarnessTurnStatus = "completed"
	HarnessTurnFailed    HarnessTurnStatus = "failed"
)

type TurnEvent struct {
	Kind       string    `json:"kind"`
	OccurredAt time.Time `json:"occurred_at"`
	Retryable  bool      `json:"retryable,omitempty"`
}

type HarnessTurn struct {
	ID              string                `json:"id"`
	SessionID       string                `json:"session_id"`
	Scope           coreworkspace.Context `json:"scope"`
	Actor           Actor                 `json:"actor"`
	Provider        string                `json:"provider"`
	Model           string                `json:"model,omitempty"`
	Status          HarnessTurnStatus     `json:"status"`
	Context         []ContextReference    `json:"context"`
	InputReference  string                `json:"input_reference,omitempty"`
	OutputReference string                `json:"output_reference,omitempty"`
	Events          []TurnEvent           `json:"events,omitempty"`
	Input           string                `json:"-"`
	Output          string                `json:"-"`
	FailureReason   string                `json:"failure_reason,omitempty"`
	CreatedAt       time.Time             `json:"created_at"`
	CompletedAt     time.Time             `json:"completed_at,omitempty"`
	Version         int64                 `json:"version"`
}

func (t HarnessTurn) Validate() error {
	if strings.TrimSpace(t.ID) == "" || strings.TrimSpace(t.SessionID) == "" || strings.TrimSpace(t.Provider) == "" {
		return fmt.Errorf("harness turn id, session id, and provider are required")
	}
	if err := t.Scope.Normalize().Validate(); err != nil {
		return fmt.Errorf("invalid harness turn scope: %w", err)
	}
	if err := t.Actor.Validate(); err != nil {
		return err
	}
	if t.Status != HarnessTurnRunning && t.Status != HarnessTurnCompleted && t.Status != HarnessTurnFailed {
		return fmt.Errorf("unsupported harness turn status %q", t.Status)
	}
	if t.Version <= 0 {
		return fmt.Errorf("harness turn version must be positive")
	}
	for _, reference := range t.Context {
		if strings.TrimSpace(reference.Reference) == "" || !knownContextOrigin(reference.Origin) || (reference.Trust != ContextTrusted && reference.Trust != ContextUntrusted) {
			return fmt.Errorf("invalid turn context reference")
		}
	}
	for _, event := range t.Events {
		if strings.TrimSpace(event.Kind) == "" {
			return fmt.Errorf("turn event kind is required")
		}
	}
	return nil
}

func knownContextOrigin(origin ContextOrigin) bool {
	return origin == ContextOriginObjective || origin == ContextOriginHistory || origin == ContextOriginKnowledge || origin == ContextOriginUser
}
