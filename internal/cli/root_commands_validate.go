package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/diasYuri/agentflow/internal/core/workflow"
	"github.com/diasYuri/agentflow/internal/workflowctl/refs"
)

func newValidateCommand(opts *options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "validate <workflow>",
		Short: "Validate a workflow",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			uc, err := buildUseCase(opts)
			if err != nil {
				return err
			}
			registry, err := newCLIProjectRegistry(opts.workspace)
			if err != nil {
				return err
			}
			ref, err := refs.NewResolver(registry).Resolve(args[0], opts.project)
			if err != nil {
				return err
			}
			plan, err := uc.Validate(cmd.Context(), ref)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "valid: %s (%d nodes)\n", plan.Workflow.Name, len(plan.Order))
			return nil
		},
	}
	cmd.Flags().StringVar(&opts.project, "project", "", "project name to resolve the workflow within")
	return cmd
}

func newGraphCommand(opts *options) *cobra.Command {
	local := *opts
	local.graphFormat = "mermaid"
	cmd := &cobra.Command{
		Use:   "graph <workflow>",
		Short: "Validate and print the workflow graph",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if local.graphFormat != "mermaid" {
				return fmt.Errorf("unsupported graph format %q", local.graphFormat)
			}
			uc, err := buildUseCase(&local)
			if err != nil {
				return err
			}
			registry, err := newCLIProjectRegistry(local.workspace)
			if err != nil {
				return err
			}
			ref, err := refs.NewResolver(registry).Resolve(args[0], local.project)
			if err != nil {
				return err
			}
			plan, err := uc.Validate(cmd.Context(), ref)
			if err != nil {
				return err
			}
			return workflow.WriteMermaidGraph(cmd.OutOrStdout(), plan)
		},
	}
	cmd.Flags().StringVar(&local.project, "project", "", "project name to resolve the workflow within")
	cmd.Flags().StringVar(&local.graphFormat, "format", "mermaid", "graph output format (mermaid)")
	return cmd
}
