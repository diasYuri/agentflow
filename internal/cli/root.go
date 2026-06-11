package cli

import (
	"context"
	"time"

	"github.com/diasYuri/agentflow/internal/daemon"
)

type options struct {
	inputs           []string
	inputJSON        string
	vars             []string
	maxConcurrency   int
	workingDir       string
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
	goalOrchestrator      string
	goalModel             string
	goalMaxRefineRounds   int
	goalMaxGenerateTries  int
	goalYes               bool
	goalSavePath          string
	goalNonInteractive    bool
	goalFile              string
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

var workflowWatchInterval = 5 * time.Second
