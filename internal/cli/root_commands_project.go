package cli

import (
	"fmt"

	"github.com/spf13/cobra"
)

func newProjectCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "project",
		Short: "Manage named project roots",
	}
	cmd.AddCommand(newProjectAddCommand(), newProjectListCommand(), newProjectRemoveCommand())
	return cmd
}

func newProjectAddCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "add <name> <path>",
		Short: "Register a project root",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			registry := newCLIProjectRegistry()
			if err := registry.Add(args[0], args[1]); err != nil {
				return err
			}
			project, err := registry.Resolve(args[0])
			if err != nil {
				return err
			}
			f := newCLIFormat(isInteractiveWriter(cmd.OutOrStdout()))
			fmt.Fprintln(cmd.OutOrStdout(), f.block(
				f.title("Project added"),
				f.keyValueLines([][2]string{
					{"name", project.Name},
					{"path", project.Path},
				}),
			))
			return nil
		},
	}
	return cmd
}

func newProjectListCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List configured projects",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			registry := newCLIProjectRegistry()
			projects, err := registry.List()
			if err != nil {
				return err
			}
			if len(projects) == 0 {
				f := newCLIFormat(isInteractiveWriter(cmd.OutOrStdout()))
				fmt.Fprintln(cmd.OutOrStdout(), f.note("No projects"))
				return nil
			}
			f := newCLIFormat(isInteractiveWriter(cmd.OutOrStdout()))
			for _, project := range projects {
				fmt.Fprintln(cmd.OutOrStdout(), f.block(
					f.section("Project"),
					f.keyValueLines([][2]string{
						{"name", project.Name},
						{"path", project.Path},
					}),
				))
			}
			return nil
		},
	}
	return cmd
}

func newProjectRemoveCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "remove <name>",
		Short: "Remove a registered project",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			registry := newCLIProjectRegistry()
			if err := registry.Remove(args[0]); err != nil {
				return err
			}
			f := newCLIFormat(isInteractiveWriter(cmd.OutOrStdout()))
			fmt.Fprintln(cmd.OutOrStdout(), f.block(
				f.title("Project removed"),
				[]string{f.labelValue("name", args[0])},
			))
			return nil
		},
	}
	return cmd
}
