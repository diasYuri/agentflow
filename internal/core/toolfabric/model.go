package toolfabric

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/diasYuri/agentflow/internal/core/maestro"
	"github.com/diasYuri/agentflow/internal/core/workflow"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type Risk string

const (
	RiskRead     Risk = "read"
	RiskLow      Risk = "low"
	RiskModerate Risk = "moderate"
	RiskHigh     Risk = "high"
	RiskCritical Risk = "critical"
)

func (r Risk) Valid() bool {
	switch r {
	case RiskRead, RiskLow, RiskModerate, RiskHigh, RiskCritical:
		return true
	default:
		return false
	}
}

func (r Risk) Rank() int {
	switch r {
	case RiskRead:
		return 0
	case RiskLow:
		return 1
	case RiskModerate:
		return 2
	case RiskHigh:
		return 3
	case RiskCritical:
		return 4
	default:
		return -1
	}
}

type SideEffect string

const (
	SideEffectNone        SideEffect = "none"
	SideEffectLocal       SideEffect = "local"
	SideEffectExternal    SideEffect = "external"
	SideEffectDestructive SideEffect = "destructive"
)

type ScopeKind string

const (
	ScopeWorkspace ScopeKind = "workspace"
	ScopeProject   ScopeKind = "project"
	ScopeSession   ScopeKind = "session"
)

type Descriptor struct {
	Name         string         `json:"name"`
	Version      string         `json:"version"`
	Description  string         `json:"description,omitempty"`
	InputSchema  map[string]any `json:"input_schema"`
	OutputSchema map[string]any `json:"output_schema,omitempty"`
	Capability   string         `json:"capability"`
	SideEffect   SideEffect     `json:"side_effect"`
	Scope        ScopeKind      `json:"scope"`
	Risk         Risk           `json:"risk"`
	Idempotent   bool           `json:"idempotent"`
}

func (d Descriptor) Validate() error {
	if strings.TrimSpace(d.Name) == "" || strings.TrimSpace(d.Version) == "" {
		return fmt.Errorf("tool descriptor name and version are required")
	}
	if strings.TrimSpace(d.Capability) == "" {
		return fmt.Errorf("tool descriptor capability is required")
	}
	if d.SideEffect != SideEffectNone && d.SideEffect != SideEffectLocal && d.SideEffect != SideEffectExternal && d.SideEffect != SideEffectDestructive {
		return fmt.Errorf("unsupported tool side effect %q", d.SideEffect)
	}
	if d.Scope != ScopeWorkspace && d.Scope != ScopeProject && d.Scope != ScopeSession {
		return fmt.Errorf("unsupported tool scope %q", d.Scope)
	}
	if !d.Risk.Valid() {
		return fmt.Errorf("unsupported tool risk %q", d.Risk)
	}
	if err := workflow.ValidateSchemaDecl(d.InputSchema, "tool.input_schema"); err != nil {
		return err
	}
	if len(d.OutputSchema) > 0 {
		if err := workflow.ValidateSchemaDecl(d.OutputSchema, "tool.output_schema"); err != nil {
			return err
		}
	}
	return nil
}

func (d Descriptor) ValidateInvocationContext(context PolicyContext) error {
	scope := context.Scope.Normalize()
	switch d.Scope {
	case ScopeWorkspace:
		return nil
	case ScopeProject:
		if strings.TrimSpace(string(scope.ProjectID)) == "" {
			return fmt.Errorf("project-scoped tool requires a project context")
		}
	case ScopeSession:
		if strings.TrimSpace(context.SessionID) == "" {
			return fmt.Errorf("session-scoped tool requires a session context")
		}
	}
	return nil
}

type Budget struct {
	RemainingCost  int64 `json:"remaining_cost,omitempty"`
	MaxResultBytes int64 `json:"max_result_bytes,omitempty"`
}

func (b Budget) Validate() error {
	if b.RemainingCost < 0 || b.MaxResultBytes < 0 {
		return fmt.Errorf("tool budget cannot be negative")
	}
	return nil
}

type PolicyContext struct {
	Scope         coreworkspace.Context `json:"scope"`
	Actor         maestro.Actor         `json:"actor"`
	SessionID     string                `json:"session_id,omitempty"`
	TaskID        string                `json:"task_id,omitempty"`
	Budget        Budget                `json:"budget,omitempty"`
	CorrelationID string                `json:"correlation_id,omitempty"`
}

func (p PolicyContext) Validate() error {
	if err := p.Scope.Normalize().Validate(); err != nil {
		return fmt.Errorf("invalid tool scope: %w", err)
	}
	if err := p.Actor.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(p.SessionID) == "" && strings.TrimSpace(p.TaskID) == "" {
		return fmt.Errorf("tool session id or task id is required")
	}
	return p.Budget.Validate()
}

type FailureKind string

const (
	FailureInput       FailureKind = "input"
	FailurePolicy      FailureKind = "policy"
	FailureApproval    FailureKind = "approval"
	FailureGrant       FailureKind = "grant"
	FailureExecution   FailureKind = "execution"
	FailureUnavailable FailureKind = "unavailable"
)

type Failure struct {
	Kind    FailureKind  `json:"kind"`
	Class   FailureClass `json:"class,omitempty"`
	Message string       `json:"message"`
}

type ArtifactReference struct {
	ID        string `json:"id"`
	Name      string `json:"name,omitempty"`
	MediaType string `json:"media_type,omitempty"`
}

type Result struct {
	Payload  json.RawMessage    `json:"payload,omitempty"`
	Artifact *ArtifactReference `json:"artifact,omitempty"`
	Masked   bool               `json:"masked"`
}

func (r Result) Validate(schema map[string]any, maxBytes int64) error {
	if len(r.Payload) == 0 && r.Artifact == nil {
		return fmt.Errorf("tool result payload or artifact is required")
	}
	if len(r.Payload) > 0 {
		if maxBytes > 0 && int64(len(r.Payload)) > maxBytes {
			return fmt.Errorf("tool result exceeds budget")
		}
		var value any
		if err := json.Unmarshal(r.Payload, &value); err != nil {
			return fmt.Errorf("decode tool result: %w", err)
		}
		if len(schema) > 0 {
			if err := workflow.ValidateSchema(value, schema, "tool.result"); err != nil {
				return err
			}
		}
	}
	if r.Artifact != nil && strings.TrimSpace(r.Artifact.ID) == "" {
		return fmt.Errorf("tool result artifact id is required")
	}
	return nil
}

type InvocationStatus string

const (
	InvocationPendingApproval InvocationStatus = "pending_approval"
	InvocationPending         InvocationStatus = "pending"
	InvocationRunning         InvocationStatus = "running"
	InvocationSucceeded       InvocationStatus = "succeeded"
	InvocationFailed          InvocationStatus = "failed"
	InvocationDenied          InvocationStatus = "denied"
	InvocationCancelled       InvocationStatus = "cancelled"
)

func (s InvocationStatus) Terminal() bool {
	return s == InvocationSucceeded || s == InvocationFailed || s == InvocationDenied || s == InvocationCancelled
}

func (s InvocationStatus) CanTransition(next InvocationStatus) bool {
	switch s {
	case InvocationPendingApproval:
		return next == InvocationPending || next == InvocationDenied || next == InvocationFailed || next == InvocationCancelled
	case InvocationPending:
		return next == InvocationRunning || next == InvocationDenied || next == InvocationCancelled
	case InvocationRunning:
		return next == InvocationSucceeded || next == InvocationFailed || next == InvocationCancelled
	default:
		return false
	}
}

type Invocation struct {
	ID                string           `json:"id"`
	Context           PolicyContext    `json:"context"`
	DescriptorName    string           `json:"descriptor_name"`
	DescriptorVersion string           `json:"descriptor_version"`
	Input             json.RawMessage  `json:"input"`
	ActionDigest      string           `json:"action_digest"`
	IdempotencyKey    string           `json:"idempotency_key"`
	Status            InvocationStatus `json:"status"`
	PolicyID          string           `json:"policy_id"`
	PolicyVersion     string           `json:"policy_version"`
	ApprovalID        string           `json:"approval_id,omitempty"`
	GrantID           string           `json:"grant_id,omitempty"`
	Result            *Result          `json:"result,omitempty"`
	Failure           *Failure         `json:"failure,omitempty"`
	CreatedAt         time.Time        `json:"created_at"`
	UpdatedAt         time.Time        `json:"updated_at"`
}

func (i Invocation) Validate() error {
	if strings.TrimSpace(i.ID) == "" || strings.TrimSpace(i.DescriptorName) == "" || strings.TrimSpace(i.DescriptorVersion) == "" || strings.TrimSpace(i.IdempotencyKey) == "" || strings.TrimSpace(i.ActionDigest) == "" {
		return fmt.Errorf("tool invocation identity is required")
	}
	if err := i.Context.Validate(); err != nil {
		return err
	}
	if !knownInvocationStatus(i.Status) {
		return fmt.Errorf("unsupported tool invocation status %q", i.Status)
	}
	return nil
}

func knownInvocationStatus(status InvocationStatus) bool {
	switch status {
	case InvocationPendingApproval, InvocationPending, InvocationRunning, InvocationSucceeded, InvocationFailed, InvocationDenied, InvocationCancelled:
		return true
	default:
		return false
	}
}

type Request struct {
	Context        PolicyContext   `json:"context"`
	Tool           string          `json:"tool"`
	Input          json.RawMessage `json:"input"`
	IdempotencyKey string          `json:"idempotency_key"`
	EstimatedCost  int64           `json:"estimated_cost,omitempty"`
	ApprovalID     string          `json:"approval_id,omitempty"`
}

func (r Request) Validate() error {
	if err := r.Context.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(r.Tool) == "" || strings.TrimSpace(r.IdempotencyKey) == "" {
		return fmt.Errorf("tool and idempotency key are required")
	}
	if r.EstimatedCost < 0 {
		return fmt.Errorf("tool estimated cost cannot be negative")
	}
	if !json.Valid(r.Input) {
		return fmt.Errorf("tool input must be valid JSON")
	}
	return nil
}

type Event struct {
	InvocationID  string           `json:"invocation_id"`
	Type          string           `json:"type"`
	Status        InvocationStatus `json:"status"`
	OccurredAt    time.Time        `json:"occurred_at"`
	CorrelationID string           `json:"correlation_id,omitempty"`
}

func ActionDigest(descriptor Descriptor, input json.RawMessage) (string, error) {
	if !json.Valid(input) {
		return "", fmt.Errorf("tool action input must be valid JSON")
	}
	payload := struct {
		Name    string          `json:"name"`
		Version string          `json:"version"`
		Input   json.RawMessage `json:"input"`
	}{Name: descriptor.Name, Version: descriptor.Version, Input: input}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}
