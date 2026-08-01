package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	coreknowledge "github.com/diasYuri/agentflow/internal/core/knowledge"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
	"github.com/diasYuri/agentflow/internal/daemon"
)

func newKnowledgeCommand(opts *options) *cobra.Command {
	cmd := &cobra.Command{Use: "knowledge", Short: "Manage durable knowledge and skills"}
	cmd.AddCommand(newKnowledgeIngestCommand(opts), newKnowledgeListCommand(opts), newKnowledgeSearchCommand(opts), newKnowledgeRemoveCommand(opts), newKnowledgeReindexCommand(opts), newKnowledgeSkillCommand(opts), newKnowledgeMemberCommand(opts))
	return cmd
}

func knowledgeScope(cmd *cobra.Command, opts *options) (coreworkspace.Context, error) {
	return resolveWorkspaceContext(cmd.Context(), opts)
}

func newKnowledgeIngestCommand(opts *options) *cobra.Command {
	var content, file, kind, source, reference, classification string
	cmd := &cobra.Command{Use: "ingest <title>", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		value, err := knowledgeContent(content, file, cmd.InOrStdin())
		if err != nil {
			return err
		}
		scope, err := knowledgeScope(cmd, opts)
		if err != nil {
			return err
		}
		result, err := daemon.NewClient("").IngestKnowledge(cmd.Context(), scope, daemon.KnowledgeIngestRequest{Kind: coreknowledge.ItemKind(kind), Title: args[0], Content: value, Classification: coreknowledge.Classification(classification), Source: coreknowledge.SourceKind(source), SourceReference: reference})
		if err != nil {
			return err
		}
		return writeKnowledge(cmd, result)
	}}
	cmd.Flags().StringVar(&content, "content", "", "knowledge content")
	cmd.Flags().StringVarP(&file, "file", "f", "", "read content from file, or - for stdin")
	cmd.Flags().StringVar(&kind, "kind", "document", "memory, document, wiki, or decision")
	cmd.Flags().StringVar(&source, "source", "user", "user, repository, internal, external, tool, or agent")
	cmd.Flags().StringVar(&reference, "source-ref", "", "source reference")
	cmd.Flags().StringVar(&classification, "classification", "internal", "public, internal, confidential, or restricted")
	_ = cmd.MarkFlagRequired("source-ref")
	return cmd
}

func newKnowledgeListCommand(opts *options) *cobra.Command {
	return &cobra.Command{Use: "list", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		scope, err := knowledgeScope(cmd, opts)
		if err != nil {
			return err
		}
		values, err := daemon.NewClient("").ListKnowledge(cmd.Context(), scope)
		if err != nil {
			return err
		}
		return writeKnowledge(cmd, values)
	}}
}

func newKnowledgeSearchCommand(opts *options) *cobra.Command {
	return &cobra.Command{Use: "search <query>", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		scope, err := knowledgeScope(cmd, opts)
		if err != nil {
			return err
		}
		values, err := daemon.NewClient("").SearchKnowledge(cmd.Context(), scope, args[0])
		if err != nil {
			return err
		}
		return writeKnowledge(cmd, values)
	}}
}

func newKnowledgeRemoveCommand(opts *options) *cobra.Command {
	return &cobra.Command{Use: "remove <id>", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		scope, err := knowledgeScope(cmd, opts)
		if err != nil {
			return err
		}
		value, err := daemon.NewClient("").RemoveKnowledge(cmd.Context(), scope, args[0])
		if err != nil {
			return err
		}
		return writeKnowledge(cmd, value)
	}}
}

func newKnowledgeReindexCommand(opts *options) *cobra.Command {
	return &cobra.Command{Use: "reindex", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		scope, err := knowledgeScope(cmd, opts)
		if err != nil {
			return err
		}
		return daemon.NewClient("").RebuildKnowledgeIndex(cmd.Context(), scope)
	}}
}

func newKnowledgeSkillCommand(opts *options) *cobra.Command {
	cmd := &cobra.Command{Use: "skill", Short: "Manage reviewed skills"}
	var instructions, source, reference, classification string
	var permissions, evidence []string
	create := &cobra.Command{Use: "create <name>", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		scope, err := knowledgeScope(cmd, opts)
		if err != nil {
			return err
		}
		values := make([]coreknowledge.TestEvidence, 0, len(evidence))
		for _, value := range evidence {
			values = append(values, coreknowledge.TestEvidence{Reference: value, Passed: true})
		}
		skill, err := daemon.NewClient("").CreateKnowledgeSkill(cmd.Context(), scope, daemon.KnowledgeSkillRequest{Name: args[0], Instructions: instructions, Permissions: permissions, Classification: coreknowledge.Classification(classification), Source: coreknowledge.SourceKind(source), SourceReference: reference, Evidence: values})
		if err != nil {
			return err
		}
		return writeKnowledge(cmd, skill)
	}}
	create.Flags().StringVar(&instructions, "instructions", "", "skill instructions")
	create.Flags().StringVar(&source, "source", "user", "skill source")
	create.Flags().StringVar(&reference, "source-ref", "", "source reference")
	create.Flags().StringVar(&classification, "classification", "internal", "skill classification")
	create.Flags().StringSliceVar(&permissions, "permission", nil, "required permission, repeatable")
	create.Flags().StringSliceVar(&evidence, "evidence", nil, "passing test evidence reference, repeatable")
	_ = create.MarkFlagRequired("instructions")
	_ = create.MarkFlagRequired("source-ref")
	cmd.AddCommand(create, &cobra.Command{Use: "list", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		scope, err := knowledgeScope(cmd, opts)
		if err != nil {
			return err
		}
		values, err := daemon.NewClient("").ListKnowledgeSkills(cmd.Context(), scope)
		if err != nil {
			return err
		}
		return writeKnowledge(cmd, values)
	}})
	for _, action := range []string{"promote", "revoke", "archive"} {
		action := action
		cmd.AddCommand(&cobra.Command{Use: action + " <id>", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
			scope, err := knowledgeScope(cmd, opts)
			if err != nil {
				return err
			}
			value, err := daemon.NewClient("").KnowledgeSkillAction(cmd.Context(), scope, args[0], action)
			if err != nil {
				return err
			}
			return writeKnowledge(cmd, value)
		}})
	}
	return cmd
}

func newKnowledgeMemberCommand(opts *options) *cobra.Command {
	cmd := &cobra.Command{Use: "member", Short: "Manage knowledge roles"}
	cmd.AddCommand(&cobra.Command{Use: "list", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		scope, err := knowledgeScope(cmd, opts)
		if err != nil {
			return err
		}
		values, err := daemon.NewClient("").ListKnowledgeRoles(cmd.Context(), scope)
		if err != nil {
			return err
		}
		return writeKnowledge(cmd, values)
	}}, &cobra.Command{Use: "grant <principal> <role>", Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		scope, err := knowledgeScope(cmd, opts)
		if err != nil {
			return err
		}
		return daemon.NewClient("").GrantKnowledgeRole(cmd.Context(), scope, coreknowledge.Membership{Scope: scope, Principal: args[0], Role: coreknowledge.Role(args[1])})
	}}, &cobra.Command{Use: "revoke <principal>", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		scope, err := knowledgeScope(cmd, opts)
		if err != nil {
			return err
		}
		return daemon.NewClient("").RevokeKnowledgeRole(cmd.Context(), scope, args[0])
	}})
	return cmd
}

func knowledgeContent(content, path string, input io.Reader) (string, error) {
	if strings.TrimSpace(path) == "" {
		if strings.TrimSpace(content) == "" {
			return "", fmt.Errorf("content or file is required")
		}
		return content, nil
	}
	if path == "-" {
		data, err := io.ReadAll(input)
		return string(data), err
	}
	data, err := os.ReadFile(path)
	return string(data), err
}

func writeKnowledge(cmd *cobra.Command, value any) error {
	encoder := json.NewEncoder(cmd.OutOrStdout())
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}
