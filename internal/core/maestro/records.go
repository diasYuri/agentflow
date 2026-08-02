package maestro

import (
	"fmt"
	"strings"
	"time"

	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type AssignmentStatus string

const (
	AssignmentProposed AssignmentStatus = "proposed"
	AssignmentAccepted AssignmentStatus = "accepted"
	AssignmentReleased AssignmentStatus = "released"
)

type AgentAssignment struct {
	ID           string                `json:"id"`
	Scope        coreworkspace.Context `json:"scope"`
	Actor        Actor                 `json:"actor"`
	ObjectiveID  string                `json:"objective_id"`
	PlanID       string                `json:"plan_id"`
	TaskID       string                `json:"task_id"`
	Provider     string                `json:"provider"`
	Model        string                `json:"model,omitempty"`
	Capabilities []string              `json:"capabilities,omitempty"`
	Capacity     int                   `json:"capacity,omitempty"`
	Requirements []string              `json:"requirements,omitempty"`
	ExecutionID  string                `json:"execution_id,omitempty"`
	SessionID    string                `json:"session_id,omitempty"`
	Status       AssignmentStatus      `json:"status"`
	CreatedAt    time.Time             `json:"created_at"`
	Version      int64                 `json:"version"`
}

type DelegationReference struct {
	ExecutionID string `json:"execution_id,omitempty"`
	SessionID   string `json:"session_id,omitempty"`
}

func (r DelegationReference) Validate() error {
	if strings.TrimSpace(r.ExecutionID) == "" && strings.TrimSpace(r.SessionID) == "" {
		return fmt.Errorf("delegation execution id or session id is required")
	}
	return nil
}

type DeliveryReceipt struct {
	ExternalRef string `json:"external_ref"`
	CIRef       string `json:"ci_ref,omitempty"`
	ReviewRef   string `json:"review_ref,omitempty"`
}

func (r DeliveryReceipt) Validate() error {
	if strings.TrimSpace(r.ExternalRef) == "" {
		return fmt.Errorf("delivery external reference is required")
	}
	return nil
}

func (a AgentAssignment) Validate() error {
	if strings.TrimSpace(a.ID) == "" || strings.TrimSpace(a.ObjectiveID) == "" || strings.TrimSpace(a.PlanID) == "" || strings.TrimSpace(a.TaskID) == "" {
		return fmt.Errorf("assignment id, objective id, plan id, and task id are required")
	}
	if err := a.Scope.Normalize().Validate(); err != nil {
		return fmt.Errorf("invalid assignment scope: %w", err)
	}
	if err := a.Actor.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(a.Provider) == "" {
		return fmt.Errorf("assignment provider is required")
	}
	if a.Status != AssignmentProposed && a.Status != AssignmentAccepted && a.Status != AssignmentReleased {
		return fmt.Errorf("unsupported assignment status %q", a.Status)
	}
	if a.Version <= 0 {
		return fmt.Errorf("assignment version must be positive")
	}
	if a.Capacity < 0 {
		return fmt.Errorf("assignment capacity cannot be negative")
	}
	return nil
}

type Decision struct {
	ID           string                `json:"id"`
	Scope        coreworkspace.Context `json:"scope"`
	Actor        Actor                 `json:"actor"`
	ObjectiveID  string                `json:"objective_id"`
	PlanID       string                `json:"plan_id,omitempty"`
	TaskID       string                `json:"task_id,omitempty"`
	AssignmentID string                `json:"assignment_id,omitempty"`
	Rule         string                `json:"rule"`
	Reason       string                `json:"reason"`
	Outcome      string                `json:"outcome,omitempty"`
	CreatedAt    time.Time             `json:"created_at"`
	Version      int64                 `json:"version"`
}

func (d Decision) Validate() error {
	if strings.TrimSpace(d.ID) == "" || strings.TrimSpace(d.ObjectiveID) == "" {
		return fmt.Errorf("decision id and objective id are required")
	}
	if err := d.Scope.Normalize().Validate(); err != nil {
		return fmt.Errorf("invalid decision scope: %w", err)
	}
	if err := d.Actor.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(d.Rule) == "" || strings.TrimSpace(d.Reason) == "" {
		return fmt.Errorf("decision rule and reason are required")
	}
	if d.Version <= 0 {
		return fmt.Errorf("decision version must be positive")
	}
	return nil
}

type EvaluationStatus string

const (
	EvaluationPassed      EvaluationStatus = "passed"
	EvaluationFailed      EvaluationStatus = "failed"
	EvaluationUnavailable EvaluationStatus = "unavailable"
)

type Evidence struct {
	Kind string `json:"kind"`
	Ref  string `json:"ref"`
}

type Evaluation struct {
	ID          string                `json:"id"`
	TraceID     string                `json:"trace_id,omitempty"`
	Scope       coreworkspace.Context `json:"scope"`
	Actor       Actor                 `json:"actor"`
	ObjectiveID string                `json:"objective_id"`
	PlanID      string                `json:"plan_id,omitempty"`
	TaskID      string                `json:"task_id,omitempty"`
	OutputRef   string                `json:"output_ref"`
	Evidence    []Evidence            `json:"evidence"`
	Status      EvaluationStatus      `json:"status"`
	Summary     string                `json:"summary,omitempty"`
	Rubric      string                `json:"rubric,omitempty"`
	Score       float64               `json:"score,omitempty"`
	Confidence  float64               `json:"confidence,omitempty"`
	CreatedAt   time.Time             `json:"created_at"`
	Version     int64                 `json:"version"`
}

func (e Evaluation) Validate() error {
	if strings.TrimSpace(e.ID) == "" || strings.TrimSpace(e.OutputRef) == "" {
		return fmt.Errorf("evaluation id and output reference are required")
	}
	if strings.TrimSpace(e.ObjectiveID) == "" && strings.TrimSpace(e.TraceID) == "" {
		return fmt.Errorf("evaluation objective id or trace id is required")
	}
	if err := e.Scope.Normalize().Validate(); err != nil {
		return fmt.Errorf("invalid evaluation scope: %w", err)
	}
	if err := e.Actor.Validate(); err != nil {
		return err
	}
	if e.Status != EvaluationPassed && e.Status != EvaluationFailed && e.Status != EvaluationUnavailable {
		return fmt.Errorf("unsupported evaluation status %q", e.Status)
	}
	for _, evidence := range e.Evidence {
		if strings.TrimSpace(evidence.Kind) == "" || strings.TrimSpace(evidence.Ref) == "" {
			return fmt.Errorf("evaluation evidence kind and reference are required")
		}
	}
	if e.Version <= 0 {
		return fmt.Errorf("evaluation version must be positive")
	}
	if e.Score < 0 || e.Score > 1 || e.Confidence < 0 || e.Confidence > 1 {
		return fmt.Errorf("evaluation score and confidence must be between zero and one")
	}
	return nil
}

type EngineeringChange struct {
	ID             string                  `json:"id"`
	Scope          coreworkspace.Context   `json:"scope"`
	Actor          Actor                   `json:"actor"`
	ObjectiveID    string                  `json:"objective_id"`
	PlanID         string                  `json:"plan_id,omitempty"`
	TaskID         string                  `json:"task_id,omitempty"`
	Repository     string                  `json:"repository"`
	BaseRevision   string                  `json:"base_revision"`
	WorktreeRef    string                  `json:"worktree_ref,omitempty"`
	EnvironmentRef string                  `json:"environment_ref,omitempty"`
	DiffRef        string                  `json:"diff_ref"`
	Verifications  []Evidence              `json:"verifications,omitempty"`
	DeliveryRef    string                  `json:"delivery_ref,omitempty"`
	Status         EngineeringChangeStatus `json:"status,omitempty"`
	MergeDecision  MergeDecision           `json:"merge_decision,omitempty"`
	RollbackRef    string                  `json:"rollback_ref,omitempty"`
	CreatedAt      time.Time               `json:"created_at"`
	Version        int64                   `json:"version"`
}

func (c EngineeringChange) Validate() error {
	if strings.TrimSpace(c.ID) == "" || strings.TrimSpace(c.ObjectiveID) == "" {
		return fmt.Errorf("engineering change id and objective id are required")
	}
	if err := c.Scope.Normalize().Validate(); err != nil {
		return fmt.Errorf("invalid engineering change scope: %w", err)
	}
	if err := c.Actor.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(c.Repository) == "" || strings.TrimSpace(c.BaseRevision) == "" || strings.TrimSpace(c.DiffRef) == "" {
		return fmt.Errorf("engineering change repository, base revision, and diff reference are required")
	}
	for _, verification := range c.Verifications {
		if strings.TrimSpace(verification.Kind) == "" || strings.TrimSpace(verification.Ref) == "" {
			return fmt.Errorf("engineering change verification kind and reference are required")
		}
	}
	if c.Version <= 0 {
		return fmt.Errorf("engineering change version must be positive")
	}
	if c.Status != "" && c.Status != ChangeDraft && c.Status != ChangeVerified && c.Status != ChangeDelivered && c.Status != ChangeMerged && c.Status != ChangeRolledBack {
		return fmt.Errorf("unsupported engineering change status %q", c.Status)
	}
	if c.MergeDecision != "" && c.MergeDecision != MergePending && c.MergeDecision != MergeApproved && c.MergeDecision != MergeRejected && c.MergeDecision != MergeRolledBack {
		return fmt.Errorf("unsupported merge decision %q", c.MergeDecision)
	}
	return nil
}

type EngineeringChangeStatus string

const (
	ChangeDraft      EngineeringChangeStatus = "draft"
	ChangeVerified   EngineeringChangeStatus = "verified"
	ChangeDelivered  EngineeringChangeStatus = "delivered"
	ChangeMerged     EngineeringChangeStatus = "merged"
	ChangeRolledBack EngineeringChangeStatus = "rolled_back"
)

type VerificationStatus string

const (
	VerificationPending VerificationStatus = "pending"
	VerificationPassed  VerificationStatus = "passed"
	VerificationFailed  VerificationStatus = "failed"
)

type VerificationReport struct {
	ID        string                `json:"id"`
	Scope     coreworkspace.Context `json:"scope"`
	Actor     Actor                 `json:"actor"`
	ChangeID  string                `json:"change_id"`
	TaskID    string                `json:"task_id,omitempty"`
	Status    VerificationStatus    `json:"status"`
	Summary   string                `json:"summary,omitempty"`
	Evidence  []Evidence            `json:"evidence"`
	CreatedAt time.Time             `json:"created_at"`
	Version   int64                 `json:"version"`
}

func (r VerificationReport) Validate() error {
	if strings.TrimSpace(r.ID) == "" || strings.TrimSpace(r.ChangeID) == "" {
		return fmt.Errorf("verification report id and change id are required")
	}
	if err := r.Scope.Normalize().Validate(); err != nil {
		return fmt.Errorf("invalid verification report scope: %w", err)
	}
	if err := r.Actor.Validate(); err != nil {
		return err
	}
	if r.Status != VerificationPending && r.Status != VerificationPassed && r.Status != VerificationFailed {
		return fmt.Errorf("unsupported verification status %q", r.Status)
	}
	if len(r.Evidence) == 0 {
		return fmt.Errorf("verification report evidence is required")
	}
	for _, evidence := range r.Evidence {
		if strings.TrimSpace(evidence.Kind) == "" || strings.TrimSpace(evidence.Ref) == "" {
			return fmt.Errorf("verification evidence kind and reference are required")
		}
	}
	if r.Version <= 0 {
		return fmt.Errorf("verification report version must be positive")
	}
	return nil
}

type DeliveryStatus string

const (
	DeliveryPending        DeliveryStatus = "pending"
	DeliverySubmitted      DeliveryStatus = "submitted"
	DeliveryCIRejected     DeliveryStatus = "ci_rejected"
	DeliveryReviewRejected DeliveryStatus = "review_rejected"
	DeliveryApproved       DeliveryStatus = "approved"
	DeliveryMerged         DeliveryStatus = "merged"
	DeliveryRolledBack     DeliveryStatus = "rolled_back"
)

type MergeDecision string

const (
	MergePending    MergeDecision = "pending"
	MergeApproved   MergeDecision = "approved"
	MergeRejected   MergeDecision = "rejected"
	MergeRolledBack MergeDecision = "rolled_back"
)

type EngineeringDelivery struct {
	ID            string                `json:"id"`
	Scope         coreworkspace.Context `json:"scope"`
	Actor         Actor                 `json:"actor"`
	ChangeID      string                `json:"change_id"`
	ExternalRef   string                `json:"external_ref,omitempty"`
	CIRef         string                `json:"ci_ref,omitempty"`
	ReviewRef     string                `json:"review_ref,omitempty"`
	Status        DeliveryStatus        `json:"status"`
	MergeDecision MergeDecision         `json:"merge_decision"`
	RollbackRef   string                `json:"rollback_ref,omitempty"`
	CreatedAt     time.Time             `json:"created_at"`
	UpdatedAt     time.Time             `json:"updated_at"`
	Version       int64                 `json:"version"`
}

func (d EngineeringDelivery) Validate() error {
	if strings.TrimSpace(d.ID) == "" || strings.TrimSpace(d.ChangeID) == "" {
		return fmt.Errorf("engineering delivery id and change id are required")
	}
	if err := d.Scope.Normalize().Validate(); err != nil {
		return fmt.Errorf("invalid engineering delivery scope: %w", err)
	}
	if err := d.Actor.Validate(); err != nil {
		return err
	}
	if d.Status != DeliveryPending && d.Status != DeliverySubmitted && d.Status != DeliveryCIRejected && d.Status != DeliveryReviewRejected && d.Status != DeliveryApproved && d.Status != DeliveryMerged && d.Status != DeliveryRolledBack {
		return fmt.Errorf("unsupported delivery status %q", d.Status)
	}
	if d.MergeDecision != MergePending && d.MergeDecision != MergeApproved && d.MergeDecision != MergeRejected && d.MergeDecision != MergeRolledBack {
		return fmt.Errorf("unsupported delivery merge decision %q", d.MergeDecision)
	}
	if d.Version <= 0 {
		return fmt.Errorf("engineering delivery version must be positive")
	}
	return nil
}
