package cli

import (
	"github.com/spf13/cobra"
)

func newWorkflowCancelCommand(provided ...*options) *cobra.Command {
	opts := projectCommandOptions(provided)
	return &cobra.Command{
		Use:   "cancel <id>",
		Short: "Cancel a running workflow",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := authorizeRunWorkspace(cmd.Context(), opts, args[0]); err != nil {
				return err
			}
			resp, err := newDaemonClient("").CancelWorkflow(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			printRun(cmd, resp.Run, isInteractiveWriter(cmd.OutOrStdout()))
			return nil
		},
	}
}

func newWorkflowPauseCommand(provided ...*options) *cobra.Command {
	opts := projectCommandOptions(provided)
	return &cobra.Command{
		Use:   "pause <id>",
		Short: "Request a graceful pause of a workflow run",
		Long: "Signal the daemon to pause the run at the next checkpoint-safe boundary. " +
			"A node currently in flight finishes (or fails) before the run halts. " +
			"Use resume to continue from the checkpoint.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := authorizeRunWorkspace(cmd.Context(), opts, args[0]); err != nil {
				return err
			}
			resp, err := newDaemonClient("").PauseWorkflow(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			printRun(cmd, resp.Run, isInteractiveWriter(cmd.OutOrStdout()))
			return nil
		},
	}
}

func newWorkflowResumeCommand(provided ...*options) *cobra.Command {
	opts := projectCommandOptions(provided)
	return &cobra.Command{
		Use:   "resume <id>",
		Short: "Resume a paused workflow run from its checkpoint",
		Long: "Restart the run from the last recorded checkpoint. " +
			"For runs paused via execution.pause_when_fail the failed node is re-executed before the run continues. " +
			"Inputs and vars are reused from the original request; no overrides are accepted to keep results reproducible.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := authorizeRunWorkspace(cmd.Context(), opts, args[0]); err != nil {
				return err
			}
			resp, err := newDaemonClient("").ResumeWorkflow(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			printRun(cmd, resp.Run, isInteractiveWriter(cmd.OutOrStdout()))
			return nil
		},
	}
}

func newWorkflowApproveCommand(provided ...*options) *cobra.Command {
	opts := projectCommandOptions(provided)
	return &cobra.Command{
		Use:   "approve <id>",
		Short: "Approve a workflow run waiting on human decision",
		Long:  "Resume a run that is waiting in the approval state. The run must be in wait_approval.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := authorizeRunWorkspace(cmd.Context(), opts, args[0]); err != nil {
				return err
			}
			resp, err := newDaemonClient("").ApproveWorkflow(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			printRun(cmd, resp.Run, isInteractiveWriter(cmd.OutOrStdout()))
			return nil
		},
	}
}

func newWorkflowRejectCommand(provided ...*options) *cobra.Command {
	opts := projectCommandOptions(provided)
	return &cobra.Command{
		Use:   "reject <id>",
		Short: "Reject a workflow run waiting on human decision",
		Long:  "Fail a run that is waiting in the approval state. The run must be in wait_approval.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := authorizeRunWorkspace(cmd.Context(), opts, args[0]); err != nil {
				return err
			}
			resp, err := newDaemonClient("").RejectWorkflow(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			printRun(cmd, resp.Run, isInteractiveWriter(cmd.OutOrStdout()))
			return nil
		},
	}
}

func newWorkflowSummaryCommand(provided ...*options) *cobra.Command {
	opts := projectCommandOptions(provided)
	var outputFormat string
	var noColor bool
	cmd := &cobra.Command{
		Use:   "summary <run_id>",
		Short: "Show workflow run summary",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := authorizeRunWorkspace(cmd.Context(), opts, args[0]); err != nil {
				return err
			}
			resp, err := newDaemonClient("").WorkflowSummary(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return renderWorkflowSummary(cmd.OutOrStdout(), resp, outputFormat, noColor)
		},
	}
	cmd.Flags().StringVar(&outputFormat, "output", "text", "output format (text or json)")
	cmd.Flags().BoolVar(&noColor, "no-color", false, "disable color output")
	return cmd
}

func newWorkflowTimelineCommand(provided ...*options) *cobra.Command {
	opts := projectCommandOptions(provided)
	var outputFormat string
	var noColor bool
	var cursor int
	var limit int
	cmd := &cobra.Command{
		Use:   "timeline <run_id>",
		Short: "Show workflow run timeline",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := authorizeRunWorkspace(cmd.Context(), opts, args[0]); err != nil {
				return err
			}
			resp, err := newDaemonClient("").WorkflowTimeline(cmd.Context(), args[0], cursor, limit)
			if err != nil {
				return err
			}
			return renderWorkflowTimeline(cmd.OutOrStdout(), resp, outputFormat, noColor)
		},
	}
	cmd.Flags().StringVar(&outputFormat, "output", "text", "output format (text or json)")
	cmd.Flags().BoolVar(&noColor, "no-color", false, "disable color output")
	cmd.Flags().IntVar(&cursor, "cursor", 0, "pagination cursor")
	cmd.Flags().IntVar(&limit, "limit", 0, "page limit (default 100, max 1000)")
	return cmd
}

func newWorkflowInspectCommand(provided ...*options) *cobra.Command {
	opts := projectCommandOptions(provided)
	var outputFormat string
	var noColor bool
	cmd := &cobra.Command{
		Use:   "inspect <run_id>",
		Short: "Inspect workflow run diagnostics",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := authorizeRunWorkspace(cmd.Context(), opts, args[0]); err != nil {
				return err
			}
			resp, err := newDaemonClient("").WorkflowInspect(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return renderWorkflowInspect(cmd.OutOrStdout(), resp, outputFormat, noColor)
		},
	}
	cmd.Flags().StringVar(&outputFormat, "output", "text", "output format (text or json)")
	cmd.Flags().BoolVar(&noColor, "no-color", false, "disable color output")
	return cmd
}
