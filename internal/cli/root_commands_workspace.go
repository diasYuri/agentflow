package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/diasYuri/agentflow/internal/bootstrap"
)

func newWorkspaceCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "workspace",
		Short: "Manage isolated workspaces",
	}
	cmd.AddCommand(
		&cobra.Command{
			Use:   "add <name>",
			Short: "Create a workspace",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				service, err := bootstrap.NewWorkspaceService("")
				if err != nil {
					return err
				}
				value, err := service.Add(cmd.Context(), args[0])
				if err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Workspace added\nname: %s\nid: %s\n", value.Name, value.ID)
				return nil
			},
		},
		&cobra.Command{
			Use:   "list",
			Short: "List workspaces",
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, args []string) error {
				service, err := bootstrap.NewWorkspaceService("")
				if err != nil {
					return err
				}
				values, err := service.List(cmd.Context())
				if err != nil {
					return err
				}
				for _, value := range values {
					fmt.Fprintf(cmd.OutOrStdout(), "Workspace\nname: %s\nid: %s\n", value.Name, value.ID)
				}
				return nil
			},
		},
		&cobra.Command{
			Use:   "remove <id-or-name>",
			Short: "Remove an empty workspace",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				service, err := bootstrap.NewWorkspaceService("")
				if err != nil {
					return err
				}
				if err := service.Remove(cmd.Context(), args[0]); err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Workspace removed\nworkspace: %s\n", args[0])
				return nil
			},
		},
	)
	return cmd
}
