package toolfabric

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

type FailureClass string

const (
	FailureClassInput       FailureClass = "input"
	FailureClassPolicy      FailureClass = "policy"
	FailureClassApproval    FailureClass = "approval"
	FailureClassGrant       FailureClass = "grant"
	FailureClassUnavailable FailureClass = "unavailable"
	FailureClassTransient   FailureClass = "transient"
	FailureClassPermanent   FailureClass = "permanent"
	FailureClassCancelled   FailureClass = "cancelled"
)

type RecoveryAction string

const (
	RecoveryRetry    RecoveryAction = "retry"
	RecoveryFallback RecoveryAction = "fallback"
	RecoveryPause    RecoveryAction = "pause"
	RecoveryCancel   RecoveryAction = "cancel"
	RecoveryRollback RecoveryAction = "rollback"
	RecoveryReplan   RecoveryAction = "replan"
	RecoveryFail     RecoveryAction = "fail"
)

func (a RecoveryAction) Valid() bool {
	switch a {
	case RecoveryRetry, RecoveryFallback, RecoveryPause, RecoveryCancel, RecoveryRollback, RecoveryReplan, RecoveryFail:
		return true
	default:
		return false
	}
}

type RecoveryPolicy struct {
	Configured               bool           `json:"configured,omitempty"`
	MaxRetries               int            `json:"max_retries"`
	Fallback                 RecoveryAction `json:"fallback"`
	ReplanRequiresApproval   bool           `json:"replan_requires_approval"`
	RollbackRequiresApproval bool           `json:"rollback_requires_approval"`
}

func DefaultRecoveryPolicy() RecoveryPolicy {
	return RecoveryPolicy{MaxRetries: 2, Fallback: RecoveryPause, ReplanRequiresApproval: true, RollbackRequiresApproval: true}
}

func (p RecoveryPolicy) Normalize() RecoveryPolicy {
	defaults := DefaultRecoveryPolicy()
	if !p.Configured {
		return defaults
	}
	if p.MaxRetries < 0 {
		p.MaxRetries = 0
	}
	if p.Fallback == "" {
		p.Fallback = defaults.Fallback
	}
	return p
}

func (p RecoveryPolicy) Validate() error {
	if p.Configured && p.MaxRetries < 0 {
		return fmt.Errorf("recovery retries cannot be negative")
	}
	p = p.Normalize()
	if !p.Fallback.Valid() {
		return fmt.Errorf("unsupported recovery fallback %q", p.Fallback)
	}
	return nil
}

type RecoveryApproval struct {
	ID           string         `json:"id"`
	IncidentID   string         `json:"incident_id"`
	Action       RecoveryAction `json:"action"`
	ActionDigest string         `json:"action_digest"`
	Context      PolicyContext  `json:"context"`
	Status       ApprovalStatus `json:"status"`
	ExpiresAt    time.Time      `json:"expires_at"`
	DecidedBy    string         `json:"decided_by,omitempty"`
}

func RecoveryActionDigest(incident Incident, action RecoveryAction) (string, error) {
	if !action.Valid() {
		return "", fmt.Errorf("unsupported recovery action %q", action)
	}
	payload, err := json.Marshal(struct {
		IncidentID string         `json:"incident_id"`
		Action     RecoveryAction `json:"action"`
		PolicyID   string         `json:"policy_id"`
		Version    string         `json:"policy_version"`
	}{incident.ID, action, incident.PolicyID, incident.PolicyVersion})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:]), nil
}

func (a RecoveryApproval) ValidFor(incident Incident, action RecoveryAction, now time.Time) error {
	digest, err := RecoveryActionDigest(incident, action)
	if err != nil || a.IncidentID != incident.ID || a.Action != action || a.ActionDigest != digest || !sameRecoveryContext(a.Context, incident.Context) {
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

func sameRecoveryContext(left, right PolicyContext) bool {
	leftScope, rightScope := left.Scope.Normalize(), right.Scope.Normalize()
	return leftScope == rightScope && left.Actor.ID == right.Actor.ID && left.Actor.Kind == right.Actor.Kind && left.SessionID == right.SessionID && left.TaskID == right.TaskID
}

type IncidentStatus string

const (
	IncidentOpen       IncidentStatus = "open"
	IncidentRecovering IncidentStatus = "recovering"
	IncidentPaused     IncidentStatus = "paused"
	IncidentResolved   IncidentStatus = "resolved"
	IncidentCancelled  IncidentStatus = "cancelled"
	IncidentFailed     IncidentStatus = "failed"
)

type Incident struct {
	ID            string         `json:"id"`
	InvocationID  string         `json:"invocation_id"`
	Context       PolicyContext  `json:"context"`
	PolicyID      string         `json:"policy_id"`
	PolicyVersion string         `json:"policy_version"`
	Failure       Failure        `json:"failure"`
	Status        IncidentStatus `json:"status"`
	Decision      RecoveryAction `json:"decision"`
	Evidence      []string       `json:"evidence,omitempty"`
	CreatedAt     time.Time      `json:"created_at"`
	UpdatedAt     time.Time      `json:"updated_at"`
}

func (i Incident) Validate() error {
	if strings.TrimSpace(i.ID) == "" || strings.TrimSpace(i.InvocationID) == "" {
		return fmt.Errorf("incident id and invocation id are required")
	}
	if err := i.Context.Validate(); err != nil {
		return err
	}
	if !i.Decision.Valid() {
		return fmt.Errorf("unsupported incident decision %q", i.Decision)
	}
	switch i.Status {
	case IncidentOpen, IncidentRecovering, IncidentPaused, IncidentResolved, IncidentCancelled, IncidentFailed:
	default:
		return fmt.Errorf("unsupported incident status %q", i.Status)
	}
	return nil
}

type RecoveryAttempt struct {
	ID           string         `json:"id"`
	IncidentID   string         `json:"incident_id"`
	InvocationID string         `json:"invocation_id"`
	Number       int            `json:"number"`
	Action       RecoveryAction `json:"action"`
	Failure      *Failure       `json:"failure,omitempty"`
	StartedAt    time.Time      `json:"started_at"`
	FinishedAt   time.Time      `json:"finished_at,omitempty"`
}

func (a RecoveryAttempt) Validate() error {
	if strings.TrimSpace(a.ID) == "" || strings.TrimSpace(a.IncidentID) == "" || strings.TrimSpace(a.InvocationID) == "" || a.Number < 1 || !a.Action.Valid() {
		return fmt.Errorf("invalid recovery attempt")
	}
	return nil
}

func ClassifyFailure(kind FailureKind, cause error) FailureClass {
	if errors.Is(cause, context.Canceled) {
		return FailureClassCancelled
	}
	if errors.Is(cause, context.DeadlineExceeded) {
		return FailureClassTransient
	}
	switch kind {
	case FailureInput:
		return FailureClassInput
	case FailurePolicy:
		return FailureClassPolicy
	case FailureApproval:
		return FailureClassApproval
	case FailureGrant:
		return FailureClassGrant
	case FailureUnavailable:
		return FailureClassUnavailable
	}
	message := strings.ToLower(cause.Error())
	if strings.Contains(message, "unavailable") || strings.Contains(message, "connection refused") || strings.Contains(message, "temporar") || strings.Contains(message, "timeout") {
		return FailureClassTransient
	}
	return FailureClassPermanent
}

func (c FailureClass) Retryable() bool {
	return c == FailureClassUnavailable || c == FailureClassTransient
}
