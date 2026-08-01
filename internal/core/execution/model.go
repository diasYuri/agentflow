package execution

import (
	"fmt"
	"strings"
	"time"

	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type Status string

const (
	StatusQueued    Status = "queued"
	StatusRunning   Status = "running"
	StatusPaused    Status = "paused"
	StatusSucceeded Status = "succeeded"
	StatusFailed    Status = "failed"
	StatusCancelled Status = "cancelled"
)

func (s Status) Terminal() bool {
	return s == StatusSucceeded || s == StatusFailed || s == StatusCancelled
}

type TargetKind string

const (
	TargetWorkflow TargetKind = "workflow"
	TargetAgent    TargetKind = "agent"
)

type Execution struct {
	ID          string                `json:"id"`
	Workspace   coreworkspace.Context `json:"workspace"`
	TargetKind  TargetKind            `json:"target_kind"`
	TaskID      string                `json:"task_id,omitempty"`
	RunID       string                `json:"run_id,omitempty"`
	Status      Status                `json:"status"`
	Priority    int                   `json:"priority,omitempty"`
	CreatedAt   time.Time             `json:"created_at"`
	UpdatedAt   time.Time             `json:"updated_at"`
	PausedAt    time.Time             `json:"paused_at,omitempty"`
	CancelledAt time.Time             `json:"cancelled_at,omitempty"`
	Version     int64                 `json:"version"`
	Environment ExecutionEnvironment  `json:"environment"`
	Checkpoint  *CheckpointReference  `json:"checkpoint,omitempty"`
}

func (e Execution) Validate() error {
	if strings.TrimSpace(e.ID) == "" {
		return fmt.Errorf("execution id is required")
	}
	if err := e.Workspace.Normalize().Validate(); err != nil {
		return fmt.Errorf("invalid execution workspace: %w", err)
	}
	if e.TargetKind != TargetWorkflow && e.TargetKind != TargetAgent {
		return fmt.Errorf("unsupported execution target %q", e.TargetKind)
	}
	if e.TargetKind == TargetWorkflow && strings.TrimSpace(e.RunID) == "" {
		return fmt.Errorf("workflow execution run id is required")
	}
	if e.TargetKind == TargetAgent && strings.TrimSpace(e.TaskID) == "" {
		return fmt.Errorf("agent execution task id is required")
	}
	if !knownStatus(e.Status) {
		return fmt.Errorf("unsupported execution status %q", e.Status)
	}
	return e.Environment.Validate()
}

func knownStatus(status Status) bool {
	switch status {
	case StatusQueued, StatusRunning, StatusPaused, StatusSucceeded, StatusFailed, StatusCancelled:
		return true
	default:
		return false
	}
}

type AttemptStatus string

const (
	AttemptRunning   AttemptStatus = "running"
	AttemptSucceeded AttemptStatus = "succeeded"
	AttemptFailed    AttemptStatus = "failed"
	AttemptCancelled AttemptStatus = "cancelled"
	AttemptLost      AttemptStatus = "lost"
)

func (s AttemptStatus) Terminal() bool { return s != AttemptRunning }

type Attempt struct {
	ID          string               `json:"id"`
	ExecutionID string               `json:"execution_id"`
	Number      int                  `json:"number"`
	Status      AttemptStatus        `json:"status"`
	Provider    string               `json:"provider,omitempty"`
	Runner      string               `json:"runner"`
	Environment ExecutionEnvironment `json:"environment"`
	WorktreeRef string               `json:"worktree_ref,omitempty"`
	SandboxRef  string               `json:"sandbox_ref,omitempty"`
	LeaseToken  int64                `json:"lease_token"`
	StartedAt   time.Time            `json:"started_at"`
	FinishedAt  time.Time            `json:"finished_at,omitempty"`
	Outcome     Outcome              `json:"outcome,omitempty"`
}

type Outcome struct {
	Error      string               `json:"error,omitempty"`
	ExitCode   *int                 `json:"exit_code,omitempty"`
	Artifacts  []ArtifactReference  `json:"artifacts,omitempty"`
	ResultRef  string               `json:"result_ref,omitempty"`
	Checkpoint *CheckpointReference `json:"checkpoint,omitempty"`
}

type ArtifactReference struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	MediaType string `json:"media_type,omitempty"`
}

type CheckpointReference struct {
	ID        string    `json:"id"`
	Version   int64     `json:"version"`
	CreatedAt time.Time `json:"created_at"`
}

type ExecutionEnvironment struct {
	WorkingDir    string         `json:"working_dir"`
	Image         string         `json:"image,omitempty"`
	ImageDigest   string         `json:"image_digest,omitempty"`
	Mounts        []Mount        `json:"mounts,omitempty"`
	Egress        EgressPolicy   `json:"egress,omitempty"`
	Limits        ResourceLimits `json:"limits,omitempty"`
	CredentialRef string         `json:"credential_ref,omitempty"`
}

type Mount struct {
	Source   string `json:"source"`
	Target   string `json:"target"`
	ReadOnly bool   `json:"read_only"`
}

type EgressPolicy string

const (
	EgressDefault EgressPolicy = ""
	EgressDenied  EgressPolicy = "denied"
	EgressAllowed EgressPolicy = "allowed"
)

type ResourceLimits struct {
	CPU     string        `json:"cpu,omitempty"`
	Memory  string        `json:"memory,omitempty"`
	Timeout time.Duration `json:"timeout,omitempty"`
}

func (e ExecutionEnvironment) Validate() error {
	if strings.TrimSpace(e.WorkingDir) == "" {
		return fmt.Errorf("execution environment working directory is required")
	}
	if e.Egress != EgressDefault && e.Egress != EgressDenied && e.Egress != EgressAllowed {
		return fmt.Errorf("unsupported egress policy %q", e.Egress)
	}
	for _, mount := range e.Mounts {
		if strings.TrimSpace(mount.Source) == "" || strings.TrimSpace(mount.Target) == "" {
			return fmt.Errorf("mount source and target are required")
		}
	}
	return nil
}

type Lease struct {
	ExecutionID  string    `json:"execution_id"`
	Owner        string    `json:"owner"`
	ExpiresAt    time.Time `json:"expires_at"`
	FencingToken int64     `json:"fencing_token"`
}

type Capacity struct {
	Workspace int `json:"workspace,omitempty"`
	Project   int `json:"project,omitempty"`
}

func (c Capacity) Validate() error {
	if c.Workspace < 0 || c.Project < 0 {
		return fmt.Errorf("execution capacity cannot be negative")
	}
	return nil
}

func (l Lease) ValidAt(now time.Time) bool {
	return l.Owner != "" && l.FencingToken > 0 && l.ExpiresAt.After(now)
}

type Event struct {
	ID          int64          `json:"id"`
	ExecutionID string         `json:"execution_id"`
	AttemptID   string         `json:"attempt_id,omitempty"`
	Type        string         `json:"type"`
	Version     int64          `json:"version"`
	OccurredAt  time.Time      `json:"occurred_at"`
	Data        map[string]any `json:"data,omitempty"`
}
