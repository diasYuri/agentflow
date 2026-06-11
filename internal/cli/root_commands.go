package cli

import "github.com/spf13/cobra"

func NewRootCommand() *cobra.Command {
	opts := &options{logFormat: "text"}
	cmd := &cobra.Command{
		Use:   "agentflow",
		Short: "Run local YAML workflows for agent coding",
	}
	cmd.AddCommand(
		newValidateCommand(opts),
		newDryRunCommand(opts),
		newRunCommand(opts),
		newGoalCommand(opts),
		newGraphCommand(opts),
		newMigrateCommand(),
		newProjectCommand(),
		newDaemonCommand(opts),
		newWorkflowCommand(opts),
		newTUICommand(),
		newWebCommand(),
		newSlackCommand(),
		newVersionCommand(),
		newCompletionCommand(cmd),
		newDoctorCommand(),
	)
	return cmd
}
