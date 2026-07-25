package cli

import "github.com/spf13/cobra"

func newWorkflowCommand(opts *options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "workflow",
		Short: "Control workflows through agentflowd",
	}
	cmd.AddCommand(
		newWorkflowRunCommand(opts),
		newWorkflowListCommand(opts),
		newWorkflowRunsCommand(opts),
		newWorkflowDefinitionsCommand(opts),
		newWorkflowStatusCommand(opts),
		newWorkflowWatchCommand(opts),
		newWorkflowLogsCommand(opts),
		newWorkflowArtifactsCommand(),
		newWorkflowArtifactCommand(),
		newWorkflowScheduleCommand(opts),
		newWorkflowCancelCommand(opts),
		newWorkflowPauseCommand(opts),
		newWorkflowResumeCommand(opts),
		newWorkflowApproveCommand(opts),
		newWorkflowRejectCommand(opts),
		newWorkflowSummaryCommand(opts),
		newWorkflowTimelineCommand(opts),
		newWorkflowInspectCommand(opts),
	)
	return cmd
}
