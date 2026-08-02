package toolfabric

import (
	"fmt"
	"sort"
	"strings"
	"time"

	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type PolicyEffect string

const (
	PolicyAllow PolicyEffect = "allow"
	PolicyDeny  PolicyEffect = "deny"
)

type Policy struct {
	ID      string       `json:"id"`
	Version string       `json:"version"`
	Rules   []PolicyRule `json:"rules"`
}

type PolicyRule struct {
	ID               string                    `json:"id"`
	Effect           PolicyEffect              `json:"effect"`
	WorkspaceID      coreworkspace.WorkspaceID `json:"workspace_id,omitempty"`
	ProjectID        coreworkspace.ProjectID   `json:"project_id,omitempty"`
	ActorIDs         []string                  `json:"actor_ids,omitempty"`
	Capabilities     []string                  `json:"capabilities,omitempty"`
	MaxRisk          Risk                      `json:"max_risk,omitempty"`
	MaxCost          int64                     `json:"max_cost,omitempty"`
	ApprovalRequired bool                      `json:"approval_required"`
	Recovery         RecoveryPolicy            `json:"recovery,omitempty"`
	Priority         int                       `json:"priority,omitempty"`
}

type PolicyDecision struct {
	Applicable       bool           `json:"applicable"`
	Allowed          bool           `json:"allowed"`
	ApprovalRequired bool           `json:"approval_required"`
	PolicyID         string         `json:"policy_id,omitempty"`
	PolicyVersion    string         `json:"policy_version,omitempty"`
	RuleID           string         `json:"rule_id,omitempty"`
	Reason           string         `json:"reason"`
	Recovery         RecoveryPolicy `json:"recovery"`
}

type Resolver struct {
	Policies []Policy
}

func (r Resolver) Resolve(context PolicyContext, descriptor Descriptor, estimatedCost int64) (PolicyDecision, error) {
	if err := context.Validate(); err != nil {
		return PolicyDecision{}, err
	}
	if err := descriptor.Validate(); err != nil {
		return PolicyDecision{}, err
	}
	if estimatedCost < 0 {
		return PolicyDecision{}, fmt.Errorf("tool estimated cost cannot be negative")
	}
	candidates := make([]policyCandidate, 0)
	for _, policy := range r.Policies {
		for _, rule := range policy.Rules {
			candidate, ok := matchRule(policy, rule, context, descriptor, estimatedCost)
			if ok {
				candidates = append(candidates, candidate)
			}
		}
	}
	if len(candidates) == 0 {
		return PolicyDecision{Reason: "no applicable policy"}, nil
	}
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].before(candidates[j]) })
	selected := candidates[0]
	return PolicyDecision{
		Applicable: true, Allowed: selected.rule.Effect == PolicyAllow, ApprovalRequired: selected.rule.ApprovalRequired,
		PolicyID: selected.policy.ID, PolicyVersion: selected.policy.Version, RuleID: selected.rule.ID, Reason: selected.reason, Recovery: selected.rule.Recovery.Normalize(),
	}, nil
}

type policyCandidate struct {
	policy            Policy
	rule              PolicyRule
	scopeSpecificity  int
	actorSpecificity  int
	actionSpecificity int
	reason            string
}

func (c policyCandidate) before(other policyCandidate) bool {
	if c.scopeSpecificity != other.scopeSpecificity {
		return c.scopeSpecificity > other.scopeSpecificity
	}
	if c.actorSpecificity != other.actorSpecificity {
		return c.actorSpecificity > other.actorSpecificity
	}
	if c.actionSpecificity != other.actionSpecificity {
		return c.actionSpecificity > other.actionSpecificity
	}
	if c.rule.Priority != other.rule.Priority {
		return c.rule.Priority > other.rule.Priority
	}
	if c.rule.Effect != other.rule.Effect {
		return c.rule.Effect == PolicyDeny
	}
	if c.policy.ID != other.policy.ID {
		return c.policy.ID < other.policy.ID
	}
	return c.rule.ID < other.rule.ID
}

func matchRule(policy Policy, rule PolicyRule, context PolicyContext, descriptor Descriptor, estimatedCost int64) (policyCandidate, bool) {
	if strings.TrimSpace(policy.ID) == "" || strings.TrimSpace(policy.Version) == "" || strings.TrimSpace(rule.ID) == "" || (rule.Effect != PolicyAllow && rule.Effect != PolicyDeny) {
		return policyCandidate{}, false
	}
	if rule.Recovery.Validate() != nil {
		return policyCandidate{}, false
	}
	scope := context.Scope.Normalize()
	scopeSpecificity := 0
	if rule.WorkspaceID != "" {
		if rule.WorkspaceID != scope.WorkspaceID {
			return policyCandidate{}, false
		}
		scopeSpecificity = 1
	}
	if rule.ProjectID != "" {
		if rule.ProjectID != scope.ProjectID {
			return policyCandidate{}, false
		}
		scopeSpecificity = 2
	}
	actorSpecificity := 0
	if len(rule.ActorIDs) > 0 {
		if !contains(rule.ActorIDs, context.Actor.ID) {
			return policyCandidate{}, false
		}
		actorSpecificity = 1
	}
	actionSpecificity := 0
	if len(rule.Capabilities) > 0 {
		if !contains(rule.Capabilities, descriptor.Capability) {
			return policyCandidate{}, false
		}
		actionSpecificity++
	}
	if rule.MaxRisk != "" {
		if !rule.MaxRisk.Valid() || descriptor.Risk.Rank() > rule.MaxRisk.Rank() {
			return policyCandidate{}, false
		}
		actionSpecificity++
	}
	if rule.MaxCost > 0 {
		if estimatedCost > rule.MaxCost {
			return policyCandidate{}, false
		}
		actionSpecificity++
	}
	if context.Budget.RemainingCost > 0 && estimatedCost > context.Budget.RemainingCost {
		return policyCandidate{}, false
	}
	return policyCandidate{policy: policy, rule: rule, scopeSpecificity: scopeSpecificity, actorSpecificity: actorSpecificity, actionSpecificity: actionSpecificity, reason: "matched policy rule"}, true
}

func contains(values []string, value string) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}
	return false
}

type ApprovalStatus string

const (
	ApprovalPending  ApprovalStatus = "pending"
	ApprovalApproved ApprovalStatus = "approved"
	ApprovalRejected ApprovalStatus = "rejected"
	ApprovalConsumed ApprovalStatus = "consumed"
)

type Approval struct {
	ID           string         `json:"id"`
	InvocationID string         `json:"invocation_id"`
	ActionDigest string         `json:"action_digest"`
	Status       ApprovalStatus `json:"status"`
	ExpiresAt    time.Time      `json:"expires_at"`
	DecidedBy    string         `json:"decided_by,omitempty"`
}

func (a Approval) ValidFor(invocation Invocation, now time.Time) error {
	if a.InvocationID != invocation.ID || a.ActionDigest != invocation.ActionDigest {
		return ErrApprovalRequired
	}
	if !a.ExpiresAt.After(now) {
		return ErrApprovalExpired
	}
	if a.Status == ApprovalConsumed {
		return ErrApprovalAlreadyUsed
	}
	if a.Status != ApprovalApproved {
		return ErrApprovalRequired
	}
	return nil
}

type SecretGrant struct {
	ID           string    `json:"id"`
	InvocationID string    `json:"invocation_id"`
	Capabilities []string  `json:"capabilities"`
	Reference    string    `json:"reference,omitempty"`
	ExpiresAt    time.Time `json:"expires_at"`
}

func (g SecretGrant) ValidFor(invocation Invocation, capability string, now time.Time) error {
	if g.InvocationID != invocation.ID || !g.ExpiresAt.After(now) || !contains(g.Capabilities, capability) {
		return ErrGrantExpired
	}
	return nil
}
