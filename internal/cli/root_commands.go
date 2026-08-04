package cli

import (
	"context"

	"github.com/spf13/cobra"
)

// Execute builds the root command, attaches the given context, and
// runs it. It is the entry point used by the cmd/agentflow binary.
func Execute(ctx context.Context) error {
	cmd := NewRootCommand()
	cmd.SetContext(ctx)
	return cmd.Execute()
}

func NewRootCommand() *cobra.Command {
	opts := &options{logFormat: "text"}
	cmd := &cobra.Command{
		Use:   "agentflow",
		Short: "Run local YAML workflows for agent coding",
	}
	cmd.PersistentFlags().StringVar(&opts.workspace, "workspace", "", "workspace id or name (default when omitted)")
	cmd.AddCommand(
		newValidateCommand(opts),
		newDryRunCommand(opts),
		newRunCommand(opts),
		newGoalCommand(opts),
		newGraphCommand(opts),
		newMigrateCommand(),
		newWorkspaceCommand(),
		newProjectCommand(opts),
		newKnowledgeCommand(opts),
		newObjectiveCommand(opts),
		newChannelMappingCommand(opts),
		newDaemonCommand(opts),
		newWorkflowCommand(opts),
		newWebCommand(),
		newSlackCommand(),
		newVersionCommand(),
		newCompletionCommand(cmd),
		newDoctorCommand(),
	)
	return cmd
}
