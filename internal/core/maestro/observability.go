package maestro

import (
	"fmt"
	"strings"
	"time"

	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type TraceStatus string

const (
	TraceSucceeded TraceStatus = "succeeded"
	TraceFailed    TraceStatus = "failed"
)

type Usage struct {
	InputTokens  int     `json:"input_tokens,omitempty"`
	OutputTokens int     `json:"output_tokens,omitempty"`
	TotalTokens  int     `json:"total_tokens,omitempty"`
	CostUSD      float64 `json:"cost_usd,omitempty"`
}

type Trace struct {
	ID            string                `json:"id"`
	Scope         coreworkspace.Context `json:"scope"`
	Actor         Actor                 `json:"actor"`
	ObjectiveID   string                `json:"objective_id,omitempty"`
	TaskID        string                `json:"task_id,omitempty"`
	AssignmentID  string                `json:"assignment_id,omitempty"`
	SessionID     string                `json:"session_id,omitempty"`
	TurnID        string                `json:"turn_id,omitempty"`
	TaskClass     string                `json:"task_class"`
	Provider      string                `json:"provider"`
	Model         string                `json:"model,omitempty"`
	Status        TraceStatus           `json:"status"`
	Usage         Usage                 `json:"usage,omitempty"`
	Duration      time.Duration         `json:"duration"`
	IncidentCount int                   `json:"incident_count,omitempty"`
	Evidence      []Evidence            `json:"evidence,omitempty"`
	CorrelationID string                `json:"correlation_id"`
	OccurredAt    time.Time             `json:"occurred_at"`
	Version       int64                 `json:"version"`
}

func (t Trace) Validate() error {
	if strings.TrimSpace(t.ID) == "" || strings.TrimSpace(t.TaskClass) == "" || strings.TrimSpace(t.Provider) == "" || strings.TrimSpace(t.CorrelationID) == "" {
		return fmt.Errorf("trace id, task class, provider, and correlation id are required")
	}
	if err := t.Scope.Normalize().Validate(); err != nil {
		return fmt.Errorf("invalid trace scope: %w", err)
	}
	if err := t.Actor.Validate(); err != nil {
		return err
	}
	if t.Status != TraceSucceeded && t.Status != TraceFailed {
		return fmt.Errorf("unsupported trace status %q", t.Status)
	}
	if t.Duration < 0 || t.IncidentCount < 0 || t.Usage.InputTokens < 0 || t.Usage.OutputTokens < 0 || t.Usage.TotalTokens < 0 || t.Usage.CostUSD < 0 {
		return fmt.Errorf("trace metrics cannot be negative")
	}
	if t.Version <= 0 {
		return fmt.Errorf("trace version must be positive")
	}
	return nil
}

type Scorecard struct {
	Scope          coreworkspace.Context `json:"scope"`
	TaskClass      string                `json:"task_class"`
	Provider       string                `json:"provider"`
	Model          string                `json:"model,omitempty"`
	SampleSize     int                   `json:"sample_size"`
	SuccessRate    float64               `json:"success_rate"`
	QualityScore   float64               `json:"quality_score"`
	AverageCostUSD float64               `json:"average_cost_usd"`
	AverageLatency time.Duration         `json:"average_latency"`
	IncidentRate   float64               `json:"incident_rate"`
	UpdatedAt      time.Time             `json:"updated_at"`
}

type EvaluationDataset struct {
	ID        string                `json:"id"`
	Scope     coreworkspace.Context `json:"scope"`
	Actor     Actor                 `json:"actor"`
	Name      string                `json:"name"`
	Rubric    string                `json:"rubric"`
	Cases     []EvaluationCase      `json:"cases"`
	CreatedAt time.Time             `json:"created_at"`
	Version   int64                 `json:"version"`
}

type EvaluationCase struct {
	ID        string     `json:"id"`
	InputRef  string     `json:"input_ref"`
	Expected  []Evidence `json:"expected,omitempty"`
	TaskClass string     `json:"task_class"`
}

func (d EvaluationDataset) Validate() error {
	if strings.TrimSpace(d.ID) == "" || strings.TrimSpace(d.Name) == "" || strings.TrimSpace(d.Rubric) == "" || len(d.Cases) == 0 || d.Version <= 0 {
		return fmt.Errorf("dataset id, name, rubric, cases, and version are required")
	}
	if err := d.Scope.Normalize().Validate(); err != nil {
		return fmt.Errorf("invalid dataset scope: %w", err)
	}
	if err := d.Actor.Validate(); err != nil {
		return err
	}
	for _, item := range d.Cases {
		if strings.TrimSpace(item.ID) == "" || strings.TrimSpace(item.InputRef) == "" || strings.TrimSpace(item.TaskClass) == "" {
			return fmt.Errorf("dataset case id, input reference, and task class are required")
		}
	}
	return nil
}

type Replay struct {
	ID        string                `json:"id"`
	Scope     coreworkspace.Context `json:"scope"`
	Actor     Actor                 `json:"actor"`
	DatasetID string                `json:"dataset_id"`
	Evidence  []Evidence            `json:"evidence"`
	Passed    bool                  `json:"passed"`
	CreatedAt time.Time             `json:"created_at"`
	Version   int64                 `json:"version"`
}

func (r Replay) Validate() error {
	if strings.TrimSpace(r.ID) == "" || strings.TrimSpace(r.DatasetID) == "" || len(r.Evidence) == 0 || r.Version <= 0 {
		return fmt.Errorf("replay id, dataset id, evidence, and version are required")
	}
	if err := r.Scope.Normalize().Validate(); err != nil {
		return fmt.Errorf("invalid replay scope: %w", err)
	}
	if err := r.Actor.Validate(); err != nil {
		return err
	}
	return nil
}

type HarnessChangeStatus string

const (
	HarnessChangeProposed HarnessChangeStatus = "proposed"
	HarnessChangePromoted HarnessChangeStatus = "promoted"
	HarnessChangeRevoked  HarnessChangeStatus = "revoked"
)

type HarnessChangeProposal struct {
	ID        string                `json:"id"`
	Scope     coreworkspace.Context `json:"scope"`
	Actor     Actor                 `json:"actor"`
	Kind      string                `json:"kind"`
	Reference string                `json:"reference"`
	DatasetID string                `json:"dataset_id"`
	ReplayID  string                `json:"replay_id"`
	Evidence  []Evidence            `json:"evidence"`
	Status    HarnessChangeStatus   `json:"status"`
	CreatedAt time.Time             `json:"created_at"`
	UpdatedAt time.Time             `json:"updated_at"`
	Version   int64                 `json:"version"`
}

func (p HarnessChangeProposal) Validate() error {
	if strings.TrimSpace(p.ID) == "" || strings.TrimSpace(p.Kind) == "" || strings.TrimSpace(p.Reference) == "" || strings.TrimSpace(p.DatasetID) == "" || strings.TrimSpace(p.ReplayID) == "" || len(p.Evidence) == 0 || p.Version <= 0 {
		return fmt.Errorf("change proposal id, kind, reference, dataset, replay, evidence, and version are required")
	}
	if err := p.Scope.Normalize().Validate(); err != nil {
		return fmt.Errorf("invalid change proposal scope: %w", err)
	}
	if err := p.Actor.Validate(); err != nil {
		return err
	}
	if p.Status != HarnessChangeProposed && p.Status != HarnessChangePromoted && p.Status != HarnessChangeRevoked {
		return fmt.Errorf("unsupported change proposal status %q", p.Status)
	}
	return nil
}

type RoutingMode string

const (
	RoutingManual    RoutingMode = "manual"
	RoutingShadow    RoutingMode = "shadow"
	RoutingAutomatic RoutingMode = "automatic"
)

type RoutingCandidate struct {
	Provider string `json:"provider"`
	Model    string `json:"model,omitempty"`
	Capacity int    `json:"capacity,omitempty"`
}

type RoutingPolicy struct {
	Mode           RoutingMode        `json:"mode"`
	Allowed        []RoutingCandidate `json:"allowed"`
	Fallback       RoutingCandidate   `json:"fallback"`
	MinimumSamples int                `json:"minimum_samples"`
	MinimumQuality float64            `json:"minimum_quality"`
	MaximumCostUSD float64            `json:"maximum_cost_usd,omitempty"`
}

func (p RoutingPolicy) Validate() error {
	if p.Mode != RoutingManual && p.Mode != RoutingShadow && p.Mode != RoutingAutomatic {
		return fmt.Errorf("unsupported routing mode %q", p.Mode)
	}
	if p.MinimumSamples < 0 || p.MinimumQuality < 0 || p.MinimumQuality > 1 || p.MaximumCostUSD < 0 {
		return fmt.Errorf("invalid routing thresholds")
	}
	if strings.TrimSpace(p.Fallback.Provider) == "" {
		return fmt.Errorf("routing fallback provider is required")
	}
	return nil
}

type RoutingDecision struct {
	ID            string                `json:"id"`
	Scope         coreworkspace.Context `json:"scope"`
	Actor         Actor                 `json:"actor"`
	ObjectiveID   string                `json:"objective_id,omitempty"`
	TaskID        string                `json:"task_id,omitempty"`
	SessionID     string                `json:"session_id,omitempty"`
	TaskClass     string                `json:"task_class"`
	Mode          RoutingMode           `json:"mode"`
	Candidates    []RoutingCandidate    `json:"candidates"`
	Selected      RoutingCandidate      `json:"selected"`
	Applied       bool                  `json:"applied"`
	Fallback      bool                  `json:"fallback"`
	Reason        string                `json:"reason"`
	CorrelationID string                `json:"correlation_id"`
	CreatedAt     time.Time             `json:"created_at"`
	Version       int64                 `json:"version"`
}

func (d RoutingDecision) Validate() error {
	if strings.TrimSpace(d.ID) == "" || strings.TrimSpace(d.TaskClass) == "" || strings.TrimSpace(d.Selected.Provider) == "" || strings.TrimSpace(d.Reason) == "" || strings.TrimSpace(d.CorrelationID) == "" {
		return fmt.Errorf("routing decision id, task class, selection, reason, and correlation id are required")
	}
	if err := d.Scope.Normalize().Validate(); err != nil {
		return fmt.Errorf("invalid routing decision scope: %w", err)
	}
	if err := d.Actor.Validate(); err != nil {
		return err
	}
	if d.Mode != RoutingManual && d.Mode != RoutingShadow && d.Mode != RoutingAutomatic || d.Version <= 0 {
		return fmt.Errorf("invalid routing decision")
	}
	return nil
}
