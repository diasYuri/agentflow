package cli

import (
	"context"
	"time"

	"github.com/diasYuri/agentflow/internal/app/goal"
	"github.com/diasYuri/agentflow/internal/daemon"
)

type options struct {
	inputs           []string
	inputJSON        string
	vars             []string
	maxConcurrency   int
	workingDir       string
	workspace        string
	project          string
	codexPath        string
	claudePath       string
	piPath           string
	opencodePath     string
	fakeProviderPath string
	logFormat        string
	eventsJSONL      string
	graphFormat      string
	dryRun           bool
	interactive      bool
	noColor          bool
	tag              string

	// Goal-specific options (used by the `agentflow goal` command).
	goalOrchestrator       string
	goalModel              string
	goalMaxRefineRounds    int
	goalMaxRefineQuestions int
	goalMaxGenerateTries   int
	goalMaxHealRounds      int
	goalHeal               bool
	goalYes                bool
	goalSavePath           string
	goalNonInteractive     bool
	goalFile               string
	goalWatch              bool
}

type workflowRunClient interface {
	RunWorkflow(context.Context, daemon.RunWorkflowRequest) (daemon.RunWorkflowResponse, error)
}

type workflowDaemonClient interface {
	ListWorkflows(context.Context) (daemon.ListWorkflowsResponse, error)
	WorkflowStatus(context.Context, string) (daemon.RunWorkflowResponse, error)
	WorkflowLogs(context.Context, string) (daemon.LogsResponse, error)
	CancelWorkflow(context.Context, string) (daemon.CancelWorkflowResponse, error)
	PauseWorkflow(context.Context, string) (daemon.PauseWorkflowResponse, error)
	ResumeWorkflow(context.Context, string) (daemon.ResumeWorkflowResponse, error)
	ApproveWorkflow(context.Context, string) (daemon.ApproveWorkflowResponse, error)
	RejectWorkflow(context.Context, string) (daemon.RejectWorkflowResponse, error)
	WorkflowArtifacts(context.Context, string) (daemon.WorkflowArtifactsResponse, error)
	WorkflowArtifact(context.Context, string, string) (daemon.WorkflowArtifactResponse, error)
	WorkflowArtifactPath(context.Context, string, string) (string, error)
	WorkflowSummary(context.Context, string) (daemon.WorkflowSummaryResponse, error)
	WorkflowTimeline(context.Context, string, int, int) (daemon.WorkflowTimelineResponse, error)
	WorkflowInspect(context.Context, string) (daemon.WorkflowInspectResponse, error)
	Status(context.Context) (daemon.DaemonStatus, error)
	Stop(context.Context) (daemon.StopResponse, error)
}

var newWorkflowRunClient = func(socketPath string) workflowRunClient {
	return daemon.NewClient(socketPath)
}

var newDaemonClient = func(socketPath string) workflowDaemonClient {
	return daemon.NewClient(socketPath)
}

// goalHealerDaemonClient is the narrow daemon surface the
// goal healer uses. Defined in the cli package (not in the
// goal package) so the goal package does not import the cli
// package — the cli wires this interface as a closure over
// daemon.NewClient at runGoal time. The interface mirrors
// goal.GoalHealerDaemonClient so the healer's tests can
// supply their own implementation while production code
// uses the real daemon client.
//
// We translate the daemon's full response types into the
// goal package's narrow response types so the cli stays
// decoupled from the goal package's internals.
type goalHealerDaemonClient interface {
	ResumeWorkflow(ctx context.Context, runID string) (goal.HealDaemonResumeResponse, error)
	CancelWorkflow(ctx context.Context, runID string) (goal.HealDaemonCancelResponse, error)
	WorkflowStatus(ctx context.Context, runID string) (goal.HealDaemonStatusResponse, error)
}

type goalHealerDaemonClientAdapter struct {
	c *daemon.Client
}

func (a *goalHealerDaemonClientAdapter) ResumeWorkflow(ctx context.Context, runID string) (goal.HealDaemonResumeResponse, error) {
	_, err := a.c.ResumeWorkflow(ctx, runID)
	return goal.HealDaemonResumeResponse{OK: err == nil}, err
}

func (a *goalHealerDaemonClientAdapter) CancelWorkflow(ctx context.Context, runID string) (goal.HealDaemonCancelResponse, error) {
	_, err := a.c.CancelWorkflow(ctx, runID)
	return goal.HealDaemonCancelResponse{OK: err == nil}, err
}

func (a *goalHealerDaemonClientAdapter) WorkflowStatus(ctx context.Context, runID string) (goal.HealDaemonStatusResponse, error) {
	resp, err := a.c.WorkflowStatus(ctx, runID)
	if err != nil {
		return goal.HealDaemonStatusResponse{}, err
	}
	return goal.HealDaemonStatusResponse{
		ID:          resp.Run.ID,
		Status:      resp.Run.Status,
		PauseReason: resp.Run.PauseReason,
	}, nil
}

var newGoalHealerDaemonClient = func(socketPath string) goalHealerDaemonClient {
	return &goalHealerDaemonClientAdapter{c: daemon.NewClient(socketPath)}
}

var workflowWatchInterval = 5 * time.Second
