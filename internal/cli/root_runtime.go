package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/spf13/cobra"

	yamlrepo "github.com/diasYuri/agentflow/internal/adapters/yaml"
	resourceapp "github.com/diasYuri/agentflow/internal/app/resource"
	"github.com/diasYuri/agentflow/internal/bootstrap"
	runworkflow "github.com/diasYuri/agentflow/internal/core/runtime"
	"github.com/diasYuri/agentflow/internal/core/workflow"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
	"github.com/diasYuri/agentflow/internal/daemon"
	"github.com/diasYuri/agentflow/internal/workflowctl/inputs"
	"github.com/diasYuri/agentflow/internal/workflowctl/paths"
	"github.com/diasYuri/agentflow/internal/workflowctl/refs"
)

type cliProjectRegistry struct {
	service interface {
		ListProjects(context.Context, string) ([]coreworkspace.Project, error)
		AddProject(context.Context, string, string, string) (coreworkspace.Project, error)
		RemoveProject(context.Context, string, string) error
		ResolveProject(context.Context, string, string) (coreworkspace.Project, error)
	}
	workspace string
}

func newCLIProjectRegistry(workspace string) (*cliProjectRegistry, error) {
	service, err := bootstrap.NewWorkspaceService("")
	if err != nil {
		return nil, err
	}
	return &cliProjectRegistry{service: service, workspace: workspace}, nil
}

func (r *cliProjectRegistry) List() ([]coreworkspace.Project, error) {
	return r.service.ListProjects(context.Background(), r.workspace)
}

func (r *cliProjectRegistry) Add(name, path string) error {
	_, err := r.service.AddProject(context.Background(), r.workspace, name, path)
	return err
}

func (r *cliProjectRegistry) Remove(name string) error {
	return r.service.RemoveProject(context.Background(), r.workspace, name)
}

func (r *cliProjectRegistry) Resolve(name string) (coreworkspace.Project, error) {
	return r.service.ResolveProject(context.Background(), r.workspace, name)
}

func resolveWorkspaceContext(ctx context.Context, opts *options) (coreworkspace.Context, error) {
	service, err := bootstrap.NewWorkspaceService("")
	if err != nil {
		return coreworkspace.Context{}, err
	}
	resolver, err := resourceapp.NewResolver(service)
	if err != nil {
		return coreworkspace.Context{}, err
	}
	return resolver.ResolveContext(ctx, opts.workspace, opts.project)
}

func assertRunWorkspace(ctx context.Context, opts *options, runID string) (daemon.WorkflowRun, error) {
	resp, err := newDaemonClient("").WorkflowStatus(ctx, runID)
	if err != nil {
		return daemon.WorkflowRun{}, err
	}
	if opts == nil || strings.TrimSpace(opts.workspace) == "" {
		return resp.Run, nil
	}
	scope, err := resolveWorkspaceContext(ctx, opts)
	if err != nil {
		return daemon.WorkflowRun{}, err
	}
	runWorkspace := strings.TrimSpace(resp.Run.WorkspaceID)
	if runWorkspace == "" {
		runWorkspace = string(coreworkspace.DefaultWorkspaceID)
	}
	if runWorkspace != string(scope.WorkspaceID) {
		return daemon.WorkflowRun{}, fmt.Errorf("workflow run %q not found", runID)
	}
	return resp.Run, nil
}

func authorizeRunWorkspace(ctx context.Context, opts *options, runID string) error {
	if opts == nil || strings.TrimSpace(opts.workspace) == "" {
		return nil
	}
	_, err := assertRunWorkspace(ctx, opts, runID)
	return err
}

func resolveWorkflowRunContext(cmd *cobra.Command, workflowRef string, opts *options) (string, string, error) {
	registry, err := newCLIProjectRegistry(opts.workspace)
	if err != nil {
		return "", "", err
	}
	resolvedRef, err := refs.NewResolver(registry).Resolve(workflowRef, opts.project)
	if err != nil {
		return "", "", err
	}

	workingDir := opts.workingDir
	workingDirExplicit := cmd.Flags().Changed("working-dir")
	projectName := strings.TrimSpace(opts.project)
	if projectName != "" && !workingDirExplicit {
		project, err := registry.Resolve(projectName)
		if err != nil {
			return "", "", err
		}
		workingDir = project.Path
	}
	normalizedWorkingDir, err := paths.ResolveAbsolute(workingDir)
	if err != nil {
		return "", "", err
	}
	return resolvedRef, normalizedWorkingDir, nil
}

func resolveDaemonWorkflowRef(ctx context.Context, ref string) (string, error) {
	if paths.IsWorkflowPath(ref) {
		abs, err := filepath.Abs(ref)
		if err != nil {
			return "", fmt.Errorf("resolve workflow path %q: %w", ref, err)
		}
		return filepath.Clean(abs), nil
	}
	repo := yamlrepo.NewWorkflowRepository()
	_, sourcePath, err := repo.Load(ctx, ref)
	if err != nil {
		return "", err
	}
	return sourcePath, nil
}

func runWorkflowViaDaemon(cmd *cobra.Command, workflowRef string, opts *options) error {
	parsedInputs, err := inputs.Parse(opts.inputs, opts.inputJSON)
	if err != nil {
		return err
	}
	vars, err := inputs.ParseVars(opts.vars)
	ref, workingDir, err := resolveWorkflowRunContext(cmd, workflowRef, opts)
	if err != nil {
		return err
	}
	ref, err = resolveDaemonWorkflowRef(cmd.Context(), ref)
	if err != nil {
		return err
	}
	codexPath, err := paths.ResolveAbsolute(opts.codexPath)
	if err != nil {
		return err
	}
	claudePath, err := paths.ResolveAbsolute(opts.claudePath)
	if err != nil {
		return err
	}
	piPath, err := paths.ResolveAbsolute(opts.piPath)
	if err != nil {
		return err
	}
	fakeProviderPath, err := paths.ResolveAbsolute(opts.fakeProviderPath)
	if err != nil {
		return err
	}
	eventsJSONL, err := paths.ResolveAbsolute(opts.eventsJSONL)
	if err != nil {
		return err
	}
	scope, err := resolveWorkspaceContext(cmd.Context(), opts)
	if err != nil {
		return err
	}
	resp, err := newWorkflowRunClient("").RunWorkflow(cmd.Context(), daemon.RunWorkflowRequest{
		WorkflowRef:      ref,
		WorkspaceID:      string(scope.WorkspaceID),
		ProjectID:        string(scope.ProjectID),
		ProjectName:      scope.ProjectName,
		Inputs:           parsedInputs,
		Vars:             vars,
		MaxConcurrency:   opts.maxConcurrency,
		WorkingDir:       workingDir,
		CodexPath:        codexPath,
		ClaudePath:       claudePath,
		PiPath:           piPath,
		FakeProviderPath: fakeProviderPath,
		LogFormat:        opts.logFormat,
		EventsJSONL:      eventsJSONL,
		DryRun:           opts.dryRun,
		Tag:              opts.tag,
	})
	if err != nil {
		return err
	}
	printRun(cmd, resp.Run, isInteractiveWriter(cmd.OutOrStdout()))
	return nil
}

func runWorkflowDryRun(cmd *cobra.Command, workflowRef string, opts *options) error {
	uc, err := buildUseCase(opts)
	if err != nil {
		return err
	}
	parsedInputs, err := inputs.Parse(opts.inputs, opts.inputJSON)
	if err != nil {
		return err
	}
	vars, err := inputs.ParseVars(opts.vars)
	if err != nil {
		return err
	}
	ref, workingDir, err := resolveWorkflowRunContext(cmd, workflowRef, opts)
	if err != nil {
		return err
	}
	scope, err := resolveWorkspaceContext(cmd.Context(), opts)
	if err != nil {
		return err
	}
	plan, resolved, err := uc.DryRun(cmd.Context(), runworkflow.RunOptions{
		WorkflowRef:    ref,
		Inputs:         parsedInputs,
		Vars:           vars,
		MaxConcurrency: opts.maxConcurrency,
		WorkingDir:     workingDir,
		Workspace:      scope,
	})
	if err != nil {
		return err
	}
	return printDryRunResult(cmd.OutOrStdout(), plan, resolved)
}
func printDryRunResult(w io.Writer, plan workflow.ExecutionPlan, resolved map[string]any) error {
	out := map[string]any{"workflow": plan.Workflow.Name, "inputs": resolved, "order": plan.Order, "nodes": plan.Nodes}
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, string(data))
	return err
}

func printRun(cmd *cobra.Command, run daemon.WorkflowRun, colored bool) {
	f := newCLIFormat(colored)
	lines := []string{
		f.labelValue("run_id", run.ID),
		f.labelValue("run_dir", run.RunDir),
		f.labelValue("status", f.status(string(run.Status))),
	}
	if run.Tag != "" {
		lines = append(lines, f.labelValue("tag", run.Tag))
	}
	if run.CurrentStep != "" {
		lines = append(lines, f.labelValue("step", run.CurrentStep))
	}
	if run.PauseReason != "" {
		lines = append(lines, f.labelValue("pause_reason", run.PauseReason))
	}
	if run.ApprovalNodeID != "" {
		lines = append(lines, f.labelValue("approval_node", run.ApprovalNodeID))
	}
	if run.ApprovalMessage != "" {
		lines = append(lines, f.labelValue("approval_message", run.ApprovalMessage))
	}
	if !run.ApprovalAt.IsZero() {
		lines = append(lines, f.labelValue("approval_at", run.ApprovalAt.Format(time.RFC3339)))
	}
	if run.ResumeCount > 0 {
		lines = append(lines, f.labelValue("resume_count", fmt.Sprint(run.ResumeCount)))
	}
	if run.Error != "" {
		lines = append(lines, f.labelValue("error", run.Error))
	}
	if run.FailureReason != "" {
		lines = append(lines, f.labelValue("failure_reason", run.FailureReason))
	}
	if run.TerminalError != "" {
		lines = append(lines, f.labelValue("terminal_error", run.TerminalError))
	}
	fmt.Fprintln(cmd.OutOrStdout(), f.block(f.title("Run"), lines))
}

type workflowOutputFormat string

const (
	workflowOutputText workflowOutputFormat = "text"
	workflowOutputJSON workflowOutputFormat = "json"
)

func renderWorkflowList(w io.Writer, runs []daemon.WorkflowRun, format string, noColor bool, interactive bool) error {
	if workflowOutputFormat(format) == workflowOutputJSON {
		data, err := json.Marshal(runs)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(w, string(data))
		return err
	}
	if len(runs) == 0 {
		_, err := fmt.Fprintln(w, newCLIFormat(noColor || !interactive).note("No workflow runs"))
		return err
	}
	effectiveNoColor := noColor || !interactive
	f := newCLIFormat(!effectiveNoColor)
	const workflowListMaxTableWidth = 100
	rows := make([]workflowListRow, 0, len(runs))
	for _, run := range runs {
		rows = append(rows, workflowListRow{
			ID:        run.ID,
			Status:    normalizeStatus(run.Status),
			Tag:       firstNonEmpty(run.Tag, "-"),
			Workflow:  run.Workflow,
			Step:      firstNonEmpty(run.CurrentStep, "-"),
			Completed: fmt.Sprintf("%d", len(run.CompletedSteps)),
			Total:     fmt.Sprintf("%d", run.TotalSteps),
			Dir:       run.RunDir,
			Age:       formatWorkflowElapsed(run),
		})
	}
	cols := []string{"ID", "TAG", "WORKFLOW", "STATUS", "STEP", "DONE", "TOTAL", "ELAPSED", "RUN DIR"}
	widths := []int{6, 10, 16, 10, 10, 4, 5, 7, 12}
	minWidths := []int{6, 6, 10, 7, 8, 4, 4, 6, 8}
	maxWidth := terminalWidth(w)
	if !interactive {
		maxWidth = 0
	}
	for i, col := range cols {
		if w := lipgloss.Width(col); w > widths[i] {
			widths[i] = w
		}
		if widths[i] < minWidths[i] {
			widths[i] = minWidths[i]
		}
	}
	if maxWidth > 0 {
		tableMaxWidth := maxWidth
		if tableMaxWidth > workflowListMaxTableWidth {
			tableMaxWidth = workflowListMaxTableWidth
		}
		widths = fitWidths(widths, tableMaxWidth-(len(widths)+3), 2, minWidths)
	}
	tableRows := make([][]string, 0, len(rows))
	for _, row := range rows {
		tableRows = append(tableRows, []string{
			row.ID,
			row.Tag,
			row.Workflow,
			row.Status,
			row.Step,
			row.Completed,
			row.Total,
			row.Age,
			row.Dir,
		})
	}
	_, err := fmt.Fprint(w, f.table(cols, tableRows, widths))
	return err
}

type workflowListRow struct {
	ID, Status, Tag, Workflow, Step, Completed, Total, Age, Dir string
}

func renderWorkflowStatus(w io.Writer, run daemon.WorkflowRun, format string, noColor bool) error {
	if workflowOutputFormat(format) == workflowOutputJSON {
		data, err := json.Marshal(run)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(w, string(data))
		return err
	}
	f := newCLIFormat(!(noColor || !isInteractiveWriter(w)))
	lines := []string{
		f.labelValue("id", run.ID),
		f.labelValue("workflow", run.Workflow),
		f.labelValue("tag", firstNonEmpty(run.Tag, "-")),
		f.labelValue("status", f.status(normalizeStatus(run.Status))),
		f.labelValue("step", firstNonEmpty(run.CurrentStep, "-")),
		f.labelValue("completed", fmt.Sprintf("%d/%d", len(run.CompletedSteps), run.TotalSteps)),
		f.labelValue("pending", fmt.Sprintf("%d", len(run.PendingSteps))),
		f.labelValue("run_dir", run.RunDir),
	}
	if run.PauseReason != "" {
		lines = append(lines, f.labelValue("pause_reason", run.PauseReason))
	}
	if run.ResumeCount > 0 {
		lines = append(lines, f.labelValue("resume_count", fmt.Sprint(run.ResumeCount)))
	}
	if run.Error != "" {
		lines = append(lines, f.labelValue("error", run.Error))
	}
	if run.FailureReason != "" {
		lines = append(lines, f.labelValue("failure_reason", run.FailureReason))
	}
	if run.ApprovalNodeID != "" {
		lines = append(lines, f.labelValue("approval_node", run.ApprovalNodeID))
	}
	if run.ApprovalMessage != "" {
		lines = append(lines, f.labelValue("approval_message", run.ApprovalMessage))
	}
	if !run.ApprovalAt.IsZero() {
		lines = append(lines, f.labelValue("approval_at", run.ApprovalAt.Format(time.RFC3339)))
	}
	if run.TerminalError != "" {
		lines = append(lines, f.labelValue("terminal_error", run.TerminalError))
	}
	if _, err := fmt.Fprintln(w, f.block(f.title("Workflow status"), lines)); err != nil {
		return err
	}
	switch normalizeStatus(run.Status) {
	case "paused":
		_, _ = fmt.Fprintln(w, f.note("hint: run `agentflow workflow resume "+run.ID+"` to continue"))
	case "wait_approval":
		_, _ = fmt.Fprintln(w, f.note("hint: run `agentflow workflow approve "+run.ID+"` or `agentflow workflow reject "+run.ID+"`"))
	}
	return nil
}

func renderWorkflowSummary(w io.Writer, resp daemon.WorkflowSummaryResponse, format string, noColor bool) error {
	if workflowOutputFormat(format) == workflowOutputJSON {
		data, err := json.Marshal(resp)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(w, string(data))
		return err
	}
	f := newCLIFormat(!(noColor || !isInteractiveWriter(w)))
	s := resp.Summary
	lines := []string{
		f.labelValue("run_id", resp.RunID),
		f.labelValue("workflow", s.Workflow),
		f.labelValue("status", f.status(normalizeStatus(s.Status))),
		f.labelValue("started_at", s.StartedAt.Format(time.RFC3339)),
	}
	if !s.FinishedAt.IsZero() {
		lines = append(lines, f.labelValue("finished_at", s.FinishedAt.Format(time.RFC3339)))
	}
	if s.DurationMS > 0 {
		lines = append(lines, f.labelValue("duration", (time.Duration(s.DurationMS)*time.Millisecond).String()))
	}
	lines = append(lines,
		f.labelValue("agent_calls", fmt.Sprint(s.AgentCalls)),
		f.labelValue("bash_calls", fmt.Sprint(s.BashCalls)),
		f.labelValue("failed_nodes", fmt.Sprint(s.FailedNodes)),
		f.labelValue("retries", fmt.Sprint(s.Retries)),
		f.labelValue("artifact_count", fmt.Sprint(s.ArtifactCount)),
	)
	if s.Tag != "" {
		lines = append(lines, f.labelValue("tag", s.Tag))
	}
	if s.FirstError != "" {
		lines = append(lines, f.labelValue("first_error", s.FirstError))
	}
	if len(s.SlowestNodes) > 0 {
		lines = append(lines, f.section("Slowest nodes"))
		for _, n := range s.SlowestNodes {
			lines = append(lines, f.labelValue(n.NodeID, (time.Duration(n.DurationMS)*time.Millisecond).String()))
		}
	}
	if len(s.AgentUsage) > 0 {
		lines = append(lines, f.section("Agent usage"))
		for _, u := range s.AgentUsage {
			lines = append(lines, f.labelValue(u.Provider, fmt.Sprintf("tokens=%d/%d cost=%.4f", u.InputTokens, u.OutputTokens, u.CostUSD)))
		}
	}
	_, err := fmt.Fprintln(w, f.block(f.title("Workflow summary"), lines))
	return err
}

func renderWorkflowTimeline(w io.Writer, resp daemon.WorkflowTimelineResponse, format string, noColor bool) error {
	if workflowOutputFormat(format) == workflowOutputJSON {
		data, err := json.Marshal(resp)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(w, string(data))
		return err
	}
	if len(resp.Entries) == 0 {
		_, err := fmt.Fprintln(w, newCLIFormat(!(noColor || !isInteractiveWriter(w))).note("No timeline entries"))
		return err
	}
	f := newCLIFormat(!(noColor || !isInteractiveWriter(w)))
	lines := []string{f.labelValue("run_id", resp.RunID)}
	for _, entry := range resp.Entries {
		nodeInfo := ""
		if entry.NodeID != "" {
			nodeInfo = fmt.Sprintf(" [%s", entry.NodeID)
			if entry.InstanceID != "" {
				nodeInfo += "/" + entry.InstanceID
			}
			if entry.Attempt > 0 {
				nodeInfo += fmt.Sprintf(" attempt=%d", entry.Attempt)
			}
			nodeInfo += "]"
		}
		duration := ""
		if entry.DurationMS > 0 {
			duration = fmt.Sprintf(" (%s)", (time.Duration(entry.DurationMS) * time.Millisecond).String())
		}
		lines = append(lines, fmt.Sprintf("%s  %s%s%s", entry.Timestamp.Format(time.RFC3339), entry.Type, nodeInfo, duration))
	}
	if resp.HasMore {
		lines = append(lines, f.note(fmt.Sprintf("--more (cursor=%d)", resp.NextCursor)))
	}
	_, err := fmt.Fprintln(w, f.block(f.title("Workflow timeline"), lines))
	return err
}

func renderWorkflowInspect(w io.Writer, resp daemon.WorkflowInspectResponse, format string, noColor bool) error {
	if workflowOutputFormat(format) == workflowOutputJSON {
		data, err := json.Marshal(resp)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(w, string(data))
		return err
	}
	f := newCLIFormat(!(noColor || !isInteractiveWriter(w)))
	lines := []string{
		f.labelValue("run_id", resp.RunID),
		f.labelValue("workflow", resp.Workflow),
		f.labelValue("status", f.status(normalizeStatus(resp.Status))),
		f.labelValue("started_at", resp.StartedAt.Format(time.RFC3339)),
	}
	if !resp.FinishedAt.IsZero() {
		lines = append(lines, f.labelValue("finished_at", resp.FinishedAt.Format(time.RFC3339)))
	}
	if resp.DurationMS > 0 {
		lines = append(lines, f.labelValue("duration", (time.Duration(resp.DurationMS)*time.Millisecond).String()))
	}
	lines = append(lines,
		f.labelValue("step", firstNonEmpty(resp.CurrentStep, "-")),
		f.labelValue("completed", fmt.Sprintf("%d/%d", len(resp.CompletedSteps), resp.TotalSteps)),
		f.labelValue("pending", fmt.Sprintf("%d", len(resp.PendingSteps))),
		f.labelValue("failed_nodes", fmt.Sprint(resp.FailedNodes)),
		f.labelValue("retries", fmt.Sprint(resp.Retries)),
		f.labelValue("agent_calls", fmt.Sprint(resp.AgentCalls)),
		f.labelValue("bash_calls", fmt.Sprint(resp.BashCalls)),
		f.labelValue("node_count", fmt.Sprint(resp.NodeCount)),
		f.labelValue("artifact_count", fmt.Sprint(resp.ArtifactCount)),
	)
	if resp.Tag != "" {
		lines = append(lines, f.labelValue("tag", resp.Tag))
	}
	if resp.ApprovalNodeID != "" {
		lines = append(lines, f.labelValue("approval_node", resp.ApprovalNodeID))
	}
	if resp.ApprovalMessage != "" {
		lines = append(lines, f.labelValue("approval_message", resp.ApprovalMessage))
	}
	if !resp.ApprovalAt.IsZero() {
		lines = append(lines, f.labelValue("approval_at", resp.ApprovalAt.Format(time.RFC3339)))
	}
	if resp.FirstError != "" {
		lines = append(lines, f.labelValue("first_error", resp.FirstError))
	}
	if resp.Error != "" {
		lines = append(lines, f.labelValue("error", resp.Error))
	}
	if resp.FailureReason != "" {
		lines = append(lines, f.labelValue("failure_reason", resp.FailureReason))
	}
	if len(resp.SlowestNodes) > 0 {
		lines = append(lines, f.section("Slowest nodes"))
		for _, n := range resp.SlowestNodes {
			lines = append(lines, f.labelValue(n.NodeID, (time.Duration(n.DurationMS)*time.Millisecond).String()))
		}
	}
	_, err := fmt.Fprintln(w, f.block(f.title("Workflow inspect"), lines))
	return err
}

func watchWorkflow(cmd *cobra.Command, runID string, format string, noColor bool) error {
	client := newDaemonClient("")
	jsonMode := workflowOutputFormat(format) == workflowOutputJSON
	firstRender := true
	for {
		resp, err := client.WorkflowStatus(cmd.Context(), runID)
		if err != nil {
			return err
		}
		if !jsonMode && !firstRender {
			if err := clearWorkflowWatchOutput(cmd.OutOrStdout()); err != nil {
				return err
			}
		}
		if err := renderWorkflowStatus(cmd.OutOrStdout(), resp.Run, format, noColor); err != nil {
			return err
		}
		firstRender = false
		if isTerminalStatus(resp.Run.Status) {
			return nil
		}
		select {
		case <-cmd.Context().Done():
			return cmd.Context().Err()
		case <-time.After(workflowWatchInterval):
		}
	}
}

func clearWorkflowWatchOutput(w io.Writer) error {
	_, err := fmt.Fprint(w, "\x1b[H\x1b[2J")
	return err
}

func normalizeStatus(status any) string {
	return strings.ToLower(fmt.Sprint(status))
}

func isTerminalStatus(status any) bool {
	switch normalizeStatus(status) {
	case "success", "failed", "cancelled", "canceled", "timeout", "paused":
		return true
	default:
		return false
	}
}

func formatAge(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	d := time.Since(t).Round(time.Second)
	if d < 0 {
		d = 0
	}
	return d.String()
}

func formatWorkflowElapsed(run daemon.WorkflowRun) string {
	if run.StartedAt.IsZero() {
		return "-"
	}
	if isTerminalStatus(run.Status) && !run.FinishedAt.IsZero() {
		d := run.FinishedAt.Sub(run.StartedAt).Round(time.Second)
		if d < 0 {
			d = 0
		}
		return d.String()
	}
	return formatAge(run.StartedAt)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func terminalWidth(w io.Writer) int {
	if f, ok := w.(*os.File); ok {
		if width := os.Getenv("COLUMNS"); width != "" {
			if n, err := strconv.Atoi(width); err == nil {
				return n
			}
		}
		if info, err := f.Stat(); err == nil && (info.Mode()&os.ModeCharDevice) != 0 {
			return 120
		}
	}
	return 0
}

func isInteractiveWriter(w io.Writer) bool { return terminalWidth(w) > 0 }

func fitWidths(widths []int, maxWidth int, gap int, minWidths []int) []int {
	result := append([]int(nil), widths...)
	if len(result) == 0 {
		return result
	}
	if len(minWidths) != len(result) {
		minWidths = nil
	}
	total := 0
	for i, width := range result {
		if width < 1 {
			width = 1
		}
		result[i] = width
		total += width
	}
	total += gap * (len(result) - 1)
	if total <= maxWidth {
		result[len(result)-1] += maxWidth - total
		return result
	}

	remaining := total - maxWidth
	for remaining > 0 {
		shrunk := false
		for i := len(result) - 1; i >= 0 && remaining > 0; i-- {
			minWidth := 1
			if minWidths != nil {
				minWidth = minWidths[i]
				if minWidth < 1 {
					minWidth = 1
				}
			}
			if result[i] <= minWidth {
				continue
			}
			result[i]--
			remaining--
			shrunk = true
		}
		if !shrunk {
			break
		}
	}
	for remaining > 0 {
		shrunk := false
		for i := len(result) - 1; i >= 0 && remaining > 0; i-- {
			if result[i] <= 1 {
				continue
			}
			result[i]--
			remaining--
			shrunk = true
		}
		if !shrunk {
			break
		}
	}
	return result
}

func padOrTruncate(value string, width int) string {
	if width <= 0 || len(value) <= width {
		return value
	}
	if width <= 1 {
		return value[:width]
	}
	return value[:width-1] + "…"
}
