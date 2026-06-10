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
		newWorkflowRunsCommand(),
		newWorkflowDefinitionsCommand(opts),
		newWorkflowStatusCommand(),
		newWorkflowWatchCommand(),
		newWorkflowLogsCommand(),
		newWorkflowArtifactsCommand(),
		newWorkflowArtifactCommand(),
		newWorkflowScheduleCommand(opts),
		newWorkflowCancelCommand(),
		newWorkflowPauseCommand(),
		newWorkflowResumeCommand(),
		newWorkflowApproveCommand(),
		newWorkflowRejectCommand(),
		newWorkflowSummaryCommand(),
		newWorkflowTimelineCommand(),
		newWorkflowInspectCommand(),
	)
	return cmd
}
