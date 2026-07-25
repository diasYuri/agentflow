package cli

import (
	corerun "github.com/diasYuri/agentflow/internal/core/run"
	runworkflow "github.com/diasYuri/agentflow/internal/core/runtime"
	"github.com/diasYuri/agentflow/internal/daemon"
	"github.com/diasYuri/agentflow/internal/workflowctl/inputs"
	"github.com/spf13/cobra"
)

func newDryRunCommand(opts *options) *cobra.Command {
	local := *opts
	cmd := &cobra.Command{
		Use:   "dry-run <workflow>",
		Short: "Validate and print the execution plan",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runWorkflowDryRun(cmd, args[0], &local)
		},
	}
	addCommonFlags(cmd, &local)
	return cmd
}

func newRunCommand(opts *options) *cobra.Command {
	local := *opts
	cmd := &cobra.Command{
		Use:   "run <workflow>",
		Short: "Run a workflow through agentflowd unless -it is set",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if local.dryRun {
				return runWorkflowDryRun(cmd, args[0], &local)
			}
			if !local.interactive {
				return runWorkflowViaDaemon(cmd, args[0], &local)
			}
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
				printRun(cmd, daemon.WorkflowRun{
					ID:            result.RunID,
					RunDir:        result.RunDir,
					Status:        corerun.RunStatus(result.Status),
					Tag:           result.Summary.Tag,
					PauseReason:   string(result.PauseReason),
					FailureReason: result.FailureReason,
				}, isInteractiveWriter(cmd.OutOrStdout()))
			}
			return err
		},
	}
	addCommonFlags(cmd, &local)
	cmd.Flags().BoolVar(&local.dryRun, "dry-run", false, "validate and plan without executing")
	cmd.Flags().StringVar(&local.tag, "tag", "", "friendly name for this workflow run")
	addInteractiveFlags(cmd, &local)
	return cmd
}
