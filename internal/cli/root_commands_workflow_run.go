package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	runworkflow "github.com/diasYuri/agentflow/internal/core/runtime"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
	"github.com/diasYuri/agentflow/internal/daemon"
	"github.com/diasYuri/agentflow/internal/workflowctl/inputs"
)

func newWorkflowRunCommand(opts *options) *cobra.Command {
	local := *opts
	cmd := &cobra.Command{
		Use:   "run <workflow>",
		Short: "Start a workflow in agentflowd",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if local.interactive {
				uc, err := buildUseCase(&local)
				if err != nil {
					return err
				}
				parsedInputs, err := inputs.Parse(local.inputs, local.inputJSON)
				if err != nil {
					return err
				}
				vars, err := inputs.ParseVars(local.vars)
				if err != nil {
					return err
				}
				ref, workingDir, err := resolveWorkflowRunContext(cmd, args[0], &local)
				if err != nil {
					return err
				}
				scope, err := resolveWorkspaceContext(cmd.Context(), &local)
				if err != nil {
					return err
				}
				result, err := uc.Run(cmd.Context(), runworkflow.RunOptions{
					WorkflowRef: ref, Inputs: parsedInputs, Vars: vars, MaxConcurrency: local.maxConcurrency,
					WorkingDir: workingDir, Workspace: scope, DryRun: local.dryRun, Tag: local.tag,
				})
				if result.RunID != "" {
					fmt.Fprintf(cmd.OutOrStdout(), "run_id: %s\nrun_dir: %s\nstatus: %s\n", result.RunID, result.RunDir, result.Status)
				}
				return err
			}
			return runWorkflowViaDaemon(cmd, args[0], &local)
		},
	}
	addCommonFlags(cmd, &local)
	cmd.Flags().BoolVar(&local.dryRun, "dry-run", false, "validate and plan without executing")
	cmd.Flags().StringVar(&local.tag, "tag", "", "friendly name for this workflow run")
	addInteractiveFlags(cmd, &local)
	return cmd
}

func newWorkflowRunsCommand(provided ...*options) *cobra.Command {
	opts := projectCommandOptions(provided)
	var outputFormat string
	var noColor bool
	cmd := &cobra.Command{
		Use:   "runs",
		Short: "List workflow runs",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			resp, err := newDaemonClient("").ListWorkflows(cmd.Context())
			if err != nil {
				return err
			}
			scope, err := resolveWorkspaceContext(cmd.Context(), opts)
			if err != nil {
				return err
			}
			filtered := make([]daemon.WorkflowRun, 0, len(resp.Runs))
			for _, run := range resp.Runs {
				runWorkspace := firstNonEmpty(run.WorkspaceID, string(coreworkspace.DefaultWorkspaceID))
				if runWorkspace == string(scope.WorkspaceID) {
					filtered = append(filtered, run)
				}
			}
			return renderWorkflowList(cmd.OutOrStdout(), filtered, outputFormat, noColor, isInteractiveWriter(cmd.OutOrStdout()))
		},
	}
	cmd.Flags().StringVar(&outputFormat, "output", "text", "output format (text or json)")
	cmd.Flags().BoolVar(&noColor, "no-color", false, "disable color output")
	return cmd
}

func newWorkflowStatusCommand(provided ...*options) *cobra.Command {
	opts := projectCommandOptions(provided)
	var outputFormat string
	var noColor bool
	var watch bool
	cmd := &cobra.Command{
		Use:   "status <id>",
		Short: "Show workflow run status",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if watch {
				if err := authorizeRunWorkspace(cmd.Context(), opts, args[0]); err != nil {
					return err
				}
				return watchWorkflow(cmd, args[0], outputFormat, noColor)
			}
			run, err := assertRunWorkspace(cmd.Context(), opts, args[0])
			if err != nil {
				return err
			}
			return renderWorkflowStatus(cmd.OutOrStdout(), run, outputFormat, noColor)
		},
	}
	cmd.Flags().StringVar(&outputFormat, "output", "text", "output format (text or json)")
	cmd.Flags().BoolVar(&noColor, "no-color", false, "disable color output")
	cmd.Flags().BoolVar(&watch, "watch", false, "watch the workflow run until it finishes")
	return cmd
}

func newWorkflowWatchCommand(provided ...*options) *cobra.Command {
	opts := projectCommandOptions(provided)
	var outputFormat string
	var noColor bool
	cmd := &cobra.Command{
		Use:   "watch <id>",
		Short: "Watch a workflow run until it finishes",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := authorizeRunWorkspace(cmd.Context(), opts, args[0]); err != nil {
				return err
			}
			return watchWorkflow(cmd, args[0], outputFormat, noColor)
		},
	}
	cmd.Flags().StringVar(&outputFormat, "output", "text", "output format (text or json)")
	cmd.Flags().BoolVar(&noColor, "no-color", false, "disable color output")
	return cmd
}

func newWorkflowLogsCommand(provided ...*options) *cobra.Command {
	opts := projectCommandOptions(provided)
	return &cobra.Command{
		Use:   "logs <id>",
		Short: "Print workflow run event logs",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := authorizeRunWorkspace(cmd.Context(), opts, args[0]); err != nil {
				return err
			}
			resp, err := newDaemonClient("").WorkflowLogs(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			for _, line := range resp.Lines {
				fmt.Fprintln(cmd.OutOrStdout(), line)
			}
			return nil
		},
	}
}
