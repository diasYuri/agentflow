package daemon

import (
	"os"
	"path/filepath"
	"time"

	corerun "github.com/diasYuri/agentflow/internal/core/run"
	runworkflow "github.com/diasYuri/agentflow/internal/core/runtime"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

const SocketName = "agentflowd.sock"
const PIDName = "agentflowd.pid"
const LogName = "agentflowd.log"
const defaultMaxConcurrentRuns = 3

type Config struct {
	MaxConcurrentRuns                   int
	MaxConcurrentExecutionsPerWorkspace int
	MaxConcurrentExecutionsPerProject   int
	SocketPath                          string
	PIDPath                             string
	LogPath                             string
	RunRoot                             string
	DBPath                              string
	CodexPath                           string
	ClaudePath                          string
	PiPath                              string
	OpencodePath                        string
	FakeProviderPath                    string
	EmbeddingProvider                   string
	EmbeddingBaseURL                    string
	EmbeddingModel                      string
	EmbeddingAPIKeyEnv                  string
}

func DefaultConfig() Config {
	root := defaultAgentFlowRoot()
	return Config{
		MaxConcurrentRuns: defaultMaxConcurrentRuns,
		SocketPath:        filepath.Join(root, SocketName),
		PIDPath:           filepath.Join(root, PIDName),
		LogPath:           filepath.Join(root, LogName),
		RunRoot:           filepath.Join(root, "runs"),
		DBPath:            filepath.Join(root, "agentflowd.sqlite"),
	}
}

func defaultAgentFlowRoot() string {
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".agentflow")
	}
	return filepath.Join(".", ".agentflow")
}

type DaemonStatus struct {
	Running   bool      `json:"running"`
	PID       int       `json:"pid"`
	StartedAt time.Time `json:"started_at"`
	Socket    string    `json:"socket"`
	Runs      int       `json:"runs"`
}

type RunWorkflowRequest struct {
	WorkflowRef      string         `json:"workflow_ref"`
	WorkspaceID      string         `json:"workspace_id,omitempty"`
	ProjectID        string         `json:"project_id,omitempty"`
	ProjectName      string         `json:"project_name,omitempty"`
	Inputs           map[string]any `json:"inputs,omitempty"`
	Vars             map[string]any `json:"vars,omitempty"`
	MaxConcurrency   int            `json:"max_concurrency,omitempty"`
	WorkingDir       string         `json:"working_dir,omitempty"`
	CodexPath        string         `json:"codex_path,omitempty"`
	ClaudePath       string         `json:"claude_path,omitempty"`
	PiPath           string         `json:"pi_path,omitempty"`
	OpencodePath     string         `json:"opencode_path,omitempty"`
	FakeProviderPath string         `json:"fake_provider_path,omitempty"`
	LogFormat        string         `json:"log_format,omitempty"`
	EventsJSONL      string         `json:"events_jsonl,omitempty"`
	ExecutionID      string         `json:"execution_id,omitempty"`
	RunRoot          string         `json:"run_root,omitempty"`
	OutputDir        string         `json:"output_dir,omitempty"`
	DryRun           bool           `json:"dry_run,omitempty"`
	Tag              string         `json:"tag,omitempty"`
	Priority         int            `json:"priority,omitempty"`
	// Source identifies how the run was created. Empty defaults to
	// "workflow" (file-loaded). Set to "goal" by the
	// `agentflow goal` orchestrator. Affects on-disk placement
	// (`runs/dynamic/<id>/` for goal runs).
	Source corerun.RunSource `json:"source,omitempty"`
	// GoalText is the raw user-typed goal, only set when Source ==
	// "goal". Persisted to the run metadata for audit / listing.
	GoalText string `json:"goal_text,omitempty"`
	// AllowUnhealthyProvider, when true, lets the run start even
	// when a provider circuit is open. By default, an open
	// circuit auto-pauses the run with reason
	// "unhealthy_provider".
	AllowUnhealthyProvider bool `json:"allow_unhealthy_provider,omitempty"`
}

type WorkflowRun struct {
	ID              string            `json:"id"`
	WorkspaceID     string            `json:"workspace_id"`
	ProjectID       string            `json:"project_id,omitempty"`
	ProjectName     string            `json:"project_name,omitempty"`
	Workflow        string            `json:"workflow"`
	RunDir          string            `json:"run_dir"`
	Status          corerun.RunStatus `json:"status"`
	StartedAt       time.Time         `json:"started_at"`
	FinishedAt      time.Time         `json:"finished_at,omitempty"`
	PausedAt        time.Time         `json:"paused_at,omitempty"`
	ApprovalAt      time.Time         `json:"approval_at,omitempty"`
	PauseReason     string            `json:"pause_reason,omitempty"`
	ApprovalNodeID  string            `json:"approval_node_id,omitempty"`
	ApprovalMessage string            `json:"approval_message,omitempty"`
	ResumeCount     int               `json:"resume_count,omitempty"`
	HealAttempts    int               `json:"heal_attempts,omitempty"`
	CurrentStep     string            `json:"current_step,omitempty"`
	CompletedSteps  []string          `json:"completed_steps,omitempty"`
	PendingSteps    []string          `json:"pending_steps,omitempty"`
	TotalSteps      int               `json:"total_steps,omitempty"`
	Error           string            `json:"error,omitempty"`
	TerminalError   string            `json:"terminal_error,omitempty"`
	FailureReason   string            `json:"failure_reason,omitempty"`
	RecentEvents    []string          `json:"recent_events,omitempty"`
	Tag             string            `json:"tag,omitempty"`
	Priority        int               `json:"priority,omitempty"`
	QueuedAt        time.Time         `json:"queued_at,omitempty"`
	ResumeQueued    bool              `json:"resume_queued,omitempty"`
	// Source identifies how the run was created. Empty means
	// "workflow" (file-loaded); "goal" marks runs produced by the
	// `agentflow goal` orchestrator. Exposed via the API so clients
	// can filter dynamic runs.
	Source  corerun.RunSource   `json:"source,omitempty"`
	Request *RunWorkflowRequest `json:"-"`
}

type RunWorkflowResponse struct {
	Run WorkflowRun `json:"run"`
}

// HealJobStatus is the lifecycle state of a heal job as
// recorded in the on-disk marker and the manager's
// in-memory map. Transitions:
//
//	pending → running → done | exhausted | abandoned
//
// `pending` is the initial state. `running` means the
// supervisor has picked it up. `done` means the heal
// converged (RunSuccess). `exhausted` means the budget
// was used without convergence. `abandoned` is reserved
// for explicit user cancellation (out of scope for the
// initial cut).
type HealJobStatus string

const (
	HealJobStatusPending   HealJobStatus = "pending"
	HealJobStatusRunning   HealJobStatus = "running"
	HealJobStatusDone      HealJobStatus = "done"
	HealJobStatusExhausted HealJobStatus = "exhausted"
	HealJobStatusAbandoned HealJobStatus = "abandoned"
)

// HealJob is the canonical DTO for the daemon-side
// self-heal queue. The on-disk marker at
// `<runDir>/heal.json` mirrors this shape so a daemon
// restart can rebuild the in-memory queue by walking the
// run dir.
//
// The marker is owned by the goal command (it writes the
// initial `pending` marker before exit) and updated by
// the HealSupervisor (atomic write via tmp + rename).
type HealJob struct {
	Version         int                     `json:"version"`
	RunID           string                  `json:"run_id"`
	WorkspaceID     string                  `json:"workspace_id"`
	ProjectID       string                  `json:"project_id,omitempty"`
	GoalText        string                  `json:"goal_text"`
	RefinedSummary  *corerun.RefinedSummary `json:"refined_summary,omitempty"`
	MaxRounds       int                     `json:"max_rounds"`
	Provider        string                  `json:"provider"`
	Model           string                  `json:"model,omitempty"`
	CreatedAt       string                  `json:"created_at,omitempty"`
	Status          HealJobStatus           `json:"status"`
	Attempts        int                     `json:"attempts"`
	LastAttemptedAt string                  `json:"last_attempted_at,omitempty"`
}

// RegisterHealJobResponse is the body of a successful
// POST /v1/heal-jobs. The handler writes the marker on
// disk and returns the persisted record so the CLI can
// confirm what the daemon is going to do.
type RegisterHealJobResponse struct {
	HealJob HealJob `json:"heal_job"`
}

// ListHealJobsResponse is the body of GET /v1/heal-jobs
// (read-only inspection; not part of the initial
// CLI-facing surface but useful for `agentflow heal list`).
type ListHealJobsResponse struct {
	HealJobs []HealJob `json:"heal_jobs"`
}

type ListWorkflowsResponse struct {
	Runs []WorkflowRun `json:"runs"`
}

type WorkflowDefinitionsResponse struct {
	Definitions []WorkflowDefinitionSummary `json:"workflow_definitions"`
}

type WorkflowDefinitionResponse struct {
	WorkflowDefinition WorkflowDefinition `json:"workflow_definition"`
}

type DeleteWorkflowDefinitionResponse struct {
	Deleted string `json:"deleted"`
}

type LogsResponse struct {
	RunID string   `json:"run_id"`
	Lines []string `json:"lines"`
}

type WorkflowEventDTO struct {
	Cursor     int            `json:"cursor"`
	Timestamp  time.Time      `json:"timestamp"`
	RunID      string         `json:"run_id"`
	Type       string         `json:"type"`
	NodeID     string         `json:"node_id,omitempty"`
	InstanceID string         `json:"instance_id,omitempty"`
	Path       []string       `json:"path,omitempty"`
	Attempt    int            `json:"attempt,omitempty"`
	Data       map[string]any `json:"data,omitempty"`
	Error      string         `json:"error,omitempty"`
}

type WorkflowEventsResponse struct {
	RunID      string             `json:"run_id"`
	Events     []WorkflowEventDTO `json:"events"`
	NextCursor int                `json:"next_cursor"`
	HasMore    bool               `json:"has_more"`
}

type APIError struct {
	Error   string `json:"error"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
}

type WorkflowArtifactsResponse struct {
	RunID      string                `json:"run_id"`
	Artifacts  []WorkflowArtifactDTO `json:"artifacts"`
	NextCursor string                `json:"next_cursor,omitempty"`
	HasMore    bool                  `json:"has_more,omitempty"`
}

type WorkflowArtifactDTO struct {
	ID           string               `json:"id"`
	Name         string               `json:"name"`
	Path         string               `json:"path"`
	Size         int64                `json:"size"`
	ContentType  string               `json:"content_type,omitempty"`
	ModifiedAt   time.Time            `json:"modified_at,omitempty"`
	RunID        string               `json:"run_id,omitempty"`
	NodeID       string               `json:"node_id,omitempty"`
	InstanceID   string               `json:"instance_id,omitempty"`
	RelativePath string               `json:"relative_path,omitempty"`
	MediaType    string               `json:"media_type,omitempty"`
	SizeBytes    int64                `json:"size_bytes,omitempty"`
	CreatedAt    time.Time            `json:"created_at,omitempty"`
	Kind         corerun.ArtifactKind `json:"kind,omitempty"`
	Description  string               `json:"description,omitempty"`
}

type WorkflowArtifactResponse struct {
	ID           string               `json:"id"`
	Name         string               `json:"name"`
	Path         string               `json:"path"`
	Size         int64                `json:"size"`
	ContentType  string               `json:"content_type,omitempty"`
	Encoding     string               `json:"encoding,omitempty"`
	Content      string               `json:"content,omitempty"`
	RunID        string               `json:"run_id,omitempty"`
	NodeID       string               `json:"node_id,omitempty"`
	InstanceID   string               `json:"instance_id,omitempty"`
	RelativePath string               `json:"relative_path,omitempty"`
	MediaType    string               `json:"media_type,omitempty"`
	SizeBytes    int64                `json:"size_bytes,omitempty"`
	CreatedAt    time.Time            `json:"created_at,omitempty"`
	Kind         corerun.ArtifactKind `json:"kind,omitempty"`
	Description  string               `json:"description,omitempty"`
	TextContent  string               `json:"text_content,omitempty"`
	Truncated    bool                 `json:"truncated,omitempty"`
	IsText       bool                 `json:"is_text,omitempty"`
}

type WorkflowNodesResponse struct {
	RunID string                  `json:"run_id"`
	Nodes []WorkflowNodeResultDTO `json:"nodes"`
}

type WorkflowNodeResponse struct {
	RunID     string                  `json:"run_id"`
	NodeID    string                  `json:"node_id"`
	Instances []WorkflowNodeResultDTO `json:"instances,omitempty"`
}

type WorkflowNodeResultDTO struct {
	NodeID     string   `json:"node_id"`
	InstanceID string   `json:"instance_id,omitempty"`
	Path       []string `json:"path,omitempty"`
	Index      *int     `json:"index,omitempty"`
	Status     string   `json:"status"`
	Output     any      `json:"output,omitempty"`
	Outputs    []any    `json:"outputs,omitempty"`
	Stdout     string   `json:"stdout,omitempty"`
	Stderr     string   `json:"stderr,omitempty"`
	Error      string   `json:"error,omitempty"`
	ExitCode   *int     `json:"exit_code,omitempty"`
	Duration   int64    `json:"duration_ms,omitempty"`
	Attempts   int      `json:"attempts,omitempty"`
}

type WorkflowPlanResponse struct {
	RunID      string         `json:"run_id"`
	Workflow   string         `json:"workflow,omitempty"`
	Metadata   map[string]any `json:"metadata,omitempty"`
	Normalized map[string]any `json:"normalized,omitempty"`
	Plan       map[string]any `json:"plan,omitempty"`
}

type WorkflowSummaryResponse struct {
	RunID   string          `json:"run_id"`
	Summary corerun.Summary `json:"summary"`
}

type WorkflowTimelineResponse struct {
	RunID      string                  `json:"run_id"`
	Entries    []corerun.TimelineEntry `json:"entries"`
	NextCursor int                     `json:"next_cursor"`
	HasMore    bool                    `json:"has_more"`
}

type WorkflowInspectResponse struct {
	RunID           string                `json:"run_id"`
	Workflow        string                `json:"workflow"`
	Status          corerun.RunStatus     `json:"status"`
	StartedAt       time.Time             `json:"started_at"`
	FinishedAt      time.Time             `json:"finished_at,omitempty"`
	ApprovalAt      time.Time             `json:"approval_at,omitempty"`
	DurationMS      int64                 `json:"duration_ms"`
	CurrentStep     string                `json:"current_step,omitempty"`
	CompletedSteps  []string              `json:"completed_steps,omitempty"`
	PendingSteps    []string              `json:"pending_steps,omitempty"`
	TotalSteps      int                   `json:"total_steps"`
	FailedNodes     int                   `json:"failed_nodes"`
	Retries         int                   `json:"retries"`
	AgentCalls      int                   `json:"agent_calls"`
	BashCalls       int                   `json:"bash_calls"`
	FirstError      string                `json:"first_error,omitempty"`
	Error           string                `json:"error,omitempty"`
	TerminalError   string                `json:"terminal_error,omitempty"`
	FailureReason   string                `json:"failure_reason,omitempty"`
	ApprovalNodeID  string                `json:"approval_node_id,omitempty"`
	ApprovalMessage string                `json:"approval_message,omitempty"`
	Tag             string                `json:"tag,omitempty"`
	ArtifactCount   int                   `json:"artifact_count"`
	NodeCount       int                   `json:"node_count"`
	SlowestNodes    []corerun.SlowestNode `json:"slowest_nodes,omitempty"`
	AgentUsage      []corerun.AgentUsage  `json:"agent_usage,omitempty"`
}

const (
	defaultEventLimit = 100
	maxEventLimit     = 1000
	MaxArtifactInline = 128 * 1024
)

type CancelWorkflowResponse struct {
	Run WorkflowRun `json:"run"`
}

type ApproveWorkflowResponse struct {
	Run WorkflowRun `json:"run"`
}

type RejectWorkflowResponse struct {
	Run WorkflowRun `json:"run"`
}

type PauseWorkflowResponse struct {
	Run WorkflowRun `json:"run"`
}

type ResumeWorkflowResponse struct {
	Run WorkflowRun `json:"run"`
}

type StopResponse struct {
	Stopping bool `json:"stopping"`
}

type ProviderHealthEntry struct {
	Name        string `json:"name"`
	Available   bool   `json:"available"`
	Reason      string `json:"reason,omitempty"`
	CircuitOpen bool   `json:"circuit_open"`
}

type ProviderHealthResponse struct {
	Providers []ProviderHealthEntry `json:"providers"`
}

func runOptions(req RunWorkflowRequest, runID string) runworkflow.RunOptions {
	return runworkflow.RunOptions{
		WorkflowRef:    req.WorkflowRef,
		RunID:          runID,
		Inputs:         req.Inputs,
		Vars:           req.Vars,
		MaxConcurrency: req.MaxConcurrency,
		WorkingDir:     req.WorkingDir,
		Workspace: coreworkspace.Context{
			WorkspaceID: coreworkspace.WorkspaceID(req.WorkspaceID),
			ProjectID:   coreworkspace.ProjectID(req.ProjectID),
			ProjectName: req.ProjectName,
			Root:        req.WorkingDir,
		}.Normalize(),
		DryRun:   req.DryRun,
		Tag:      req.Tag,
		Source:   req.Source,
		GoalText: req.GoalText,
	}
}

func resumeOptions(req RunWorkflowRequest, runID string) runworkflow.RunOptions {
	return runworkflow.RunOptions{
		ResumeRunID: runID,
		WorkingDir:  req.WorkingDir,
		Workspace: coreworkspace.Context{
			WorkspaceID: coreworkspace.WorkspaceID(req.WorkspaceID),
			ProjectID:   coreworkspace.ProjectID(req.ProjectID),
			ProjectName: req.ProjectName,
			Root:        req.WorkingDir,
		}.Normalize(),
		// On resume we re-use the original request's Source. The
		// goal orchestrator writes Source / GoalText on the
		// persisted RunWorkflowRequest; the manager rehydrates
		// them from the SQLite row when resuming, so the
		// ExecutionRequest here only needs the bits that differ.
	}
}
