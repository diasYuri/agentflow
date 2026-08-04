package cli

import (
	"encoding/json"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	corechannel "github.com/diasYuri/agentflow/internal/core/channel"
	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
	"github.com/diasYuri/agentflow/internal/daemon"
)

func newObjectiveCommand(opts *options) *cobra.Command {
	cmd := &cobra.Command{Use: "objective", Short: "Manage Maestro objectives and plans"}
	cmd.PersistentFlags().StringVar(&opts.project, "project", "", "project name in the selected workspace")
	cmd.AddCommand(
		&cobra.Command{Use: "create <intent>", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
			scope, err := resolveWorkspaceContext(cmd.Context(), opts)
			if err != nil {
				return err
			}
			value, err := daemon.NewClient("").CreateObjectiveV2(cmd.Context(), daemon.CreateObjectiveV2Request{ChannelCommand: daemon.LocalChannelCommand(scope), Intent: args[0]})
			if err != nil {
				return err
			}
			return writeChannelJSON(cmd, value)
		}},
		&cobra.Command{Use: "list", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			scope, err := resolveWorkspaceContext(cmd.Context(), opts)
			if err != nil {
				return err
			}
			values, cursor, err := daemon.NewClient("").ListObjectivesV2(cmd.Context(), daemon.LocalChannelCommand(scope), "", 100)
			if err != nil {
				return err
			}
			return writeChannelJSON(cmd, map[string]any{"objectives": values, "next_cursor": cursor})
		}},
		&cobra.Command{Use: "get <id>", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error { return runObjectiveGet(cmd, opts, args[0]) }},
		&cobra.Command{Use: "plan <id>", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error { return runObjectiveAction(cmd, opts, args[0], "plan") }},
		&cobra.Command{Use: "approve <id>", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
			return runObjectiveAction(cmd, opts, args[0], "approve")
		}},
		&cobra.Command{Use: "pause <id>", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error { return runObjectiveAction(cmd, opts, args[0], "pause") }},
		&cobra.Command{Use: "cancel <id>", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error { return runObjectiveAction(cmd, opts, args[0], "cancel") }},
		&cobra.Command{Use: "plan-get <id>", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
			scope, err := resolveWorkspaceContext(cmd.Context(), opts)
			if err != nil {
				return err
			}
			value, err := daemon.NewClient("").GetPlanV2(cmd.Context(), daemon.LocalChannelCommand(scope), args[0])
			if err != nil {
				return err
			}
			return writeChannelJSON(cmd, value)
		}},
	)
	return cmd
}

func runObjectiveGet(cmd *cobra.Command, opts *options, id string) error {
	scope, err := resolveWorkspaceContext(cmd.Context(), opts)
	if err != nil {
		return err
	}
	value, err := daemon.NewClient("").GetObjectiveV2(cmd.Context(), daemon.LocalChannelCommand(scope), id)
	if err != nil {
		return err
	}
	return writeChannelJSON(cmd, value)
}

func runObjectiveAction(cmd *cobra.Command, opts *options, id, action string) error {
	scope, err := resolveWorkspaceContext(cmd.Context(), opts)
	if err != nil {
		return err
	}
	value, err := daemon.NewClient("").ObjectiveActionV2(cmd.Context(), daemon.LocalChannelCommand(scope), id, action)
	if err != nil {
		return err
	}
	return writeChannelJSON(cmd, value)
}

func newChannelMappingCommand(opts *options) *cobra.Command {
	cmd := &cobra.Command{Use: "channel-mapping", Short: "Manage authorized external channel identities"}
	var channel, externalWorkspace, externalUser, actorID, actorKind, displayName string
	var projects, actions []string
	create := &cobra.Command{Use: "create", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		scope, err := resolveWorkspaceContext(cmd.Context(), &options{workspace: opts.workspace})
		if err != nil {
			return err
		}
		projectIDs := make([]coreworkspace.ProjectID, 0, len(projects))
		for _, value := range projects {
			projectIDs = append(projectIDs, coreworkspace.ProjectID(value))
		}
		value := corechannel.IdentityMapping{ID: uuid.NewString(), Channel: channel, ExternalWorkspaceID: externalWorkspace, ExternalUserID: externalUser, Actor: coremaestro.Actor{ID: actorID, Kind: coremaestro.ActorKind(actorKind), DisplayName: displayName}, WorkspaceID: scope.WorkspaceID, ProjectIDs: projectIDs, Actions: actions}
		created, err := daemon.NewClient("").CreateChannelMappingV2(cmd.Context(), value)
		if err != nil {
			return err
		}
		return writeChannelJSON(cmd, created)
	}}
	create.Flags().StringVar(&channel, "channel", "", "channel source, for example slack")
	create.Flags().StringVar(&externalWorkspace, "external-workspace", "", "external workspace or tenant id")
	create.Flags().StringVar(&externalUser, "external-user", "", "external user or service id")
	create.Flags().StringVar(&actorID, "actor", "", "canonical actor id")
	create.Flags().StringVar(&actorKind, "actor-kind", "user", "user, service, or channel")
	create.Flags().StringVar(&displayName, "display-name", "", "actor display name")
	create.Flags().StringSliceVar(&projects, "project-id", nil, "allowed project id, repeatable")
	create.Flags().StringSliceVar(&actions, "action", nil, "allowed gateway action, repeatable")
	for _, flag := range []string{"channel", "external-workspace", "external-user", "actor", "action"} {
		_ = create.MarkFlagRequired(flag)
	}
	cmd.AddCommand(create, &cobra.Command{Use: "list", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		values, err := daemon.NewClient("").ListChannelMappingsV2(cmd.Context(), channel)
		if err != nil {
			return err
		}
		return writeChannelJSON(cmd, values)
	}}, &cobra.Command{Use: "revoke <id>", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		return daemon.NewClient("").RevokeChannelMappingV2(cmd.Context(), args[0])
	}})
	cmd.PersistentFlags().StringVar(&channel, "channel", "", "filter by channel source")
	return cmd
}

func writeChannelJSON(cmd *cobra.Command, value any) error {
	encoder := json.NewEncoder(cmd.OutOrStdout())
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}
