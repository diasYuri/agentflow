package cli

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/diasYuri/agentflow/internal/daemon"
)

func newWorkflowArtifactsCommand() *cobra.Command {
	var outputFormat string
	cmd := &cobra.Command{
		Use:   "artifacts <run_id>",
		Short: "List artifacts for a workflow run",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			resp, err := newDaemonClient("").WorkflowArtifacts(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return renderWorkflowArtifacts(cmd.OutOrStdout(), resp, outputFormat)
		},
	}
	cmd.Flags().StringVar(&outputFormat, "output", "text", "output format (text or json)")
	return cmd
}

func newWorkflowArtifactCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "artifact",
		Short: "Inspect a workflow artifact",
	}
	cmd.AddCommand(newWorkflowArtifactShowCommand(), newWorkflowArtifactPathCommand())
	return cmd
}

func newWorkflowArtifactShowCommand() *cobra.Command {
	var outputFormat string
	cmd := &cobra.Command{
		Use:   "show <run_id> <artifact_id>",
		Short: "Show artifact content and metadata",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			resp, err := newDaemonClient("").WorkflowArtifact(cmd.Context(), args[0], args[1])
			if err != nil {
				return err
			}
			return renderWorkflowArtifact(cmd.OutOrStdout(), resp, outputFormat)
		},
	}
	cmd.Flags().StringVar(&outputFormat, "output", "text", "output format (text or json)")
	return cmd
}

func newWorkflowArtifactPathCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "path <run_id> <artifact_id>",
		Short: "Print local filesystem path for an artifact",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			path, err := newDaemonClient("").WorkflowArtifactPath(cmd.Context(), args[0], args[1])
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), path)
			return nil
		},
	}
	return cmd
}

func renderWorkflowArtifacts(w io.Writer, resp daemon.WorkflowArtifactsResponse, format string) error {
	if workflowOutputFormat(format) == workflowOutputJSON {
		data, err := json.Marshal(resp)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(w, string(data))
		return err
	}
	if len(resp.Artifacts) == 0 {
		_, err := fmt.Fprintln(w, newCLIFormat(isInteractiveWriter(w)).note("No artifacts"))
		return err
	}
	f := newCLIFormat(isInteractiveWriter(w))
	headers := []string{"ID", "NAME", "TYPE", "SIZE", "NODE", "INSTANCE"}
	widths := []int{28, 24, 18, 10, 14, 14}
	rows := make([][]string, 0, len(resp.Artifacts))
	for _, a := range resp.Artifacts {
		rows = append(rows, []string{
			a.ID,
			a.Name,
			a.MediaType,
			humanizeBytes(a.SizeBytes),
			firstNonEmpty(a.NodeID, "-"),
			firstNonEmpty(a.InstanceID, "-"),
		})
	}
	_, err := fmt.Fprint(w, f.table(headers, rows, widths))
	return err
}

func renderWorkflowArtifact(w io.Writer, resp daemon.WorkflowArtifactResponse, format string) error {
	if workflowOutputFormat(format) == workflowOutputJSON {
		data, err := json.Marshal(resp)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(w, string(data))
		return err
	}
	f := newCLIFormat(isInteractiveWriter(w))
	lines := []string{
		f.labelValue("id", resp.ID),
		f.labelValue("name", resp.Name),
		f.labelValue("size", humanizeBytes(resp.SizeBytes)),
		f.labelValue("media_type", resp.MediaType),
		f.labelValue("kind", string(resp.Kind)),
	}
	if resp.NodeID != "" {
		lines = append(lines, f.labelValue("node_id", resp.NodeID))
	}
	if resp.InstanceID != "" {
		lines = append(lines, f.labelValue("instance_id", resp.InstanceID))
	}
	if resp.Description != "" {
		lines = append(lines, f.labelValue("description", resp.Description))
	}
	if resp.Truncated {
		lines = append(lines, f.labelValue("truncated", fmt.Sprintf("true (limit %d bytes)", daemon.MaxArtifactInline)))
	}
	if resp.IsText {
		lines = append(lines, f.section("Content"))
		lines = append(lines, resp.TextContent)
	} else if resp.Content != "" {
		lines = append(lines, f.section("Content"))
		lines = append(lines, f.note(fmt.Sprintf("[binary content, %s encoded, %s]", resp.Encoding, humanizeBytes(resp.SizeBytes))))
	} else {
		lines = append(lines, f.note(fmt.Sprintf("[binary content omitted, size %s]", humanizeBytes(resp.SizeBytes))))
	}
	for _, line := range lines {
		if _, err := fmt.Fprintln(w, line); err != nil {
			return err
		}
	}
	return nil
}

func humanizeBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	if n < 1024*1024 {
		return fmt.Sprintf("%.1f KiB", float64(n)/1024)
	}
	return fmt.Sprintf("%.1f MiB", float64(n)/(1024*1024))
}
