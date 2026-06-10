package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	corerun "github.com/diasYuri/agentflow/internal/core/run"
)

func (m *Manager) maskerForRun(run WorkflowRun) *corerun.SecretMasker {
	if run.Request != nil && len(run.Request.Vars) > 0 {
		masker := corerun.NewSecretMasker(run.Request.Vars)
		return &masker
	}
	return nil
}

func (m *Manager) loadArtifactIndex(runDir string) (map[string]corerun.Artifact, error) {
	indexPath := filepath.Join(runDir, "artifacts", "index.json")
	data, err := os.ReadFile(indexPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var index map[string]corerun.Artifact
	if err := json.Unmarshal(data, &index); err != nil {
		return nil, err
	}
	if index == nil {
		return map[string]corerun.Artifact{}, nil
	}
	return index, nil
}

func (m *Manager) fallbackScanArtifacts(runDir string) ([]WorkflowArtifactDTO, error) {
	var artifacts []WorkflowArtifactDTO
	artifactsDir := filepath.Join(runDir, "artifacts")
	if err := filepath.WalkDir(artifactsDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		if isSymlink(path) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(artifactsDir, path)
		if err != nil {
			return err
		}
		artifacts = append(artifacts, WorkflowArtifactDTO{
			ID:          rel,
			Name:        filepath.Base(rel),
			Path:        rel,
			Size:        info.Size(),
			ContentType: detectFileContentType(path),
			ModifiedAt:  info.ModTime(),
		})
		return nil
	}); err != nil {
		return nil, err
	}
	return artifacts, nil
}

func isTextMediaType(mt string) bool {
	return strings.HasPrefix(mt, "text/") ||
		mt == "application/json" ||
		mt == "application/x-yaml" ||
		mt == "application/javascript" ||
		mt == "application/xml" ||
		mt == "application/sql"
}

func validateArtifactRelativePath(rel string) error {
	if rel == "" {
		return fmt.Errorf("path is empty")
	}
	clean := filepath.Clean(rel)
	if filepath.IsAbs(clean) {
		return fmt.Errorf("path is absolute")
	}
	if strings.Contains(clean, "..") {
		return fmt.Errorf("path contains ..")
	}
	if strings.HasPrefix(filepath.ToSlash(clean), "..") {
		return fmt.Errorf("path escapes base directory")
	}
	return nil
}

func validateArtifactAncestors(baseDir, rel string) error {
	current := baseDir
	parts := strings.Split(filepath.ToSlash(filepath.Clean(rel)), "/")
	for i, part := range parts {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("artifact path is a symlink")
		}
		if i < len(parts)-1 && !info.IsDir() {
			return fmt.Errorf("path is not a directory")
		}
	}
	return nil
}

func (m *Manager) WorkflowArtifacts(runID string) (WorkflowArtifactsResponse, error) {
	run, ok := m.WorkflowStatus(runID)
	if !ok {
		return WorkflowArtifactsResponse{}, os.ErrNotExist
	}
	resp := WorkflowArtifactsResponse{
		RunID:     runID,
		Artifacts: []WorkflowArtifactDTO{},
	}
	index, err := m.loadArtifactIndex(run.RunDir)
	if err != nil {
		return WorkflowArtifactsResponse{}, err
	}
	if len(index) > 0 {
		for _, a := range index {
			resp.Artifacts = append(resp.Artifacts, artifactToDTO(a))
		}
		sort.Slice(resp.Artifacts, func(i, j int) bool {
			return resp.Artifacts[i].ID < resp.Artifacts[j].ID
		})
		return resp, nil
	}
	// Fallback to filesystem scan for old runs without index.
	artifacts, err := m.fallbackScanArtifacts(run.RunDir)
	if err != nil {
		return WorkflowArtifactsResponse{}, err
	}
	resp.Artifacts = artifacts
	return resp, nil
}

func (m *Manager) WorkflowArtifact(runID, artifactID string) (WorkflowArtifactResponse, error) {
	logMemStats(m.logger, "WorkflowArtifact start", slog.String("run_id", runID), slog.String("artifact_id", artifactID))
	defer func() {
		logMemStats(m.logger, "WorkflowArtifact end", slog.String("run_id", runID), slog.String("artifact_id", artifactID))
	}()
	run, ok := m.WorkflowStatus(runID)
	if !ok {
		return WorkflowArtifactResponse{}, os.ErrNotExist
	}
	index, err := m.loadArtifactIndex(run.RunDir)
	if err != nil {
		return WorkflowArtifactResponse{}, err
	}
	var artifact corerun.Artifact
	if len(index) > 0 {
		var found bool
		artifact, found = index[artifactID]
		if !found {
			return WorkflowArtifactResponse{}, os.ErrNotExist
		}
	}
	artifactsDir := filepath.Join(run.RunDir, "artifacts")
	var path string
	if artifact.ID != "" {
		path, err = safeJoin(artifactsDir, artifact.RelativePath)
		if err != nil {
			return WorkflowArtifactResponse{}, err
		}
	} else {
		path, err = safeJoin(artifactsDir, artifactID)
		if err != nil {
			return WorkflowArtifactResponse{}, fmt.Errorf("invalid artifact id: %w", err)
		}
	}
	if isSymlink(path) {
		return WorkflowArtifactResponse{}, fmt.Errorf("symlink not allowed")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return WorkflowArtifactResponse{}, os.ErrNotExist
		}
		return WorkflowArtifactResponse{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return WorkflowArtifactResponse{}, err
	}
	masker := m.maskerForRun(run)
	if masker != nil {
		data = []byte(masker.MaskString(string(data)))
	}
	mt := artifact.MediaType
	if mt == "" {
		mt = http.DetectContentType(data)
	}
	text := isTextMediaType(mt)
	resp := WorkflowArtifactResponse{
		ID:           artifactID,
		Name:         filepath.Base(artifactID),
		Path:         artifactID,
		Size:         info.Size(),
		ContentType:  mt,
		RunID:        runID,
		NodeID:       artifact.NodeID,
		InstanceID:   artifact.InstanceID,
		RelativePath: artifact.RelativePath,
		MediaType:    mt,
		SizeBytes:    info.Size(),
		CreatedAt:    artifact.CreatedAt,
		Kind:         artifact.Kind,
		Description:  artifact.Description,
		IsText:       text,
	}
	if text {
		resp.Encoding = "text"
		if len(data) > MaxArtifactInline {
			resp.Truncated = true
			resp.TextContent = string(data[:MaxArtifactInline])
		} else {
			resp.TextContent = string(data)
		}
	} else {
		resp.Encoding = "base64"
		resp.Truncated = true
	}
	return resp, nil
}

func safeJoin(base, rel string) (string, error) {
	if err := validateArtifactRelativePath(rel); err != nil {
		return "", err
	}
	if err := validateArtifactAncestors(base, rel); err != nil {
		return "", err
	}
	return filepath.Join(base, filepath.FromSlash(rel)), nil
}

func isSymlink(path string) bool {
	fi, err := os.Lstat(path)
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeSymlink != 0
}

func detectFileContentType(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	var sample [512]byte
	n, err := file.Read(sample[:])
	if err != nil && n == 0 {
		return ""
	}
	return http.DetectContentType(sample[:n])
}

func (m *Manager) WorkflowArtifactPath(runID, artifactID string) (string, error) {
	run, ok := m.WorkflowStatus(runID)
	if !ok {
		return "", os.ErrNotExist
	}
	index, err := m.loadArtifactIndex(run.RunDir)
	if err != nil {
		return "", err
	}
	if len(index) == 0 {
		return "", fmt.Errorf("artifact index not available for run %s", runID)
	}
	artifact, found := index[artifactID]
	if !found {
		return "", os.ErrNotExist
	}
	artifactsDir := filepath.Join(run.RunDir, "artifacts")
	path, err := safeJoin(artifactsDir, artifact.RelativePath)
	if err != nil {
		return "", err
	}
	if isSymlink(path) {
		return "", fmt.Errorf("symlink not allowed")
	}
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", os.ErrNotExist
		}
		return "", err
	}
	return path, nil
}

func (m *Manager) WorkflowNodes(runID string) (WorkflowNodesResponse, error) {
	logMemStats(m.logger, "WorkflowNodes start", slog.String("run_id", runID))
	defer func(start time.Time) {
		logMemStats(m.logger, "WorkflowNodes end", slog.String("run_id", runID), slog.Duration("elapsed", time.Since(start)))
	}(time.Now())
	run, ok := m.WorkflowStatus(runID)
	if !ok {
		return WorkflowNodesResponse{}, os.ErrNotExist
	}
	resp := WorkflowNodesResponse{
		RunID: runID,
		Nodes: []WorkflowNodeResultDTO{},
	}
	nodesDir := filepath.Join(run.RunDir, "nodes")
	masker := m.maskerForRun(run)
	nodes, _, err := collectNodeResults(nodesDir, "", masker)
	if err != nil {
		return WorkflowNodesResponse{}, err
	}
	resp.Nodes = append(resp.Nodes, nodes...)
	sort.Slice(resp.Nodes, func(i, j int) bool {
		if resp.Nodes[i].NodeID != resp.Nodes[j].NodeID {
			return resp.Nodes[i].NodeID < resp.Nodes[j].NodeID
		}
		if resp.Nodes[i].InstanceID != resp.Nodes[j].InstanceID {
			return resp.Nodes[i].InstanceID < resp.Nodes[j].InstanceID
		}
		ii, ji := -1, -1
		if resp.Nodes[i].Index != nil {
			ii = *resp.Nodes[i].Index
		}
		if resp.Nodes[j].Index != nil {
			ji = *resp.Nodes[j].Index
		}
		return ii < ji
	})
	return resp, nil
}

func (m *Manager) WorkflowNode(runID, nodeID string) (WorkflowNodeResponse, error) {
	run, ok := m.WorkflowStatus(runID)
	if !ok {
		return WorkflowNodeResponse{}, os.ErrNotExist
	}
	resp := WorkflowNodeResponse{
		RunID:  runID,
		NodeID: nodeID,
	}
	nodesDir := filepath.Join(run.RunDir, "nodes")
	masker := m.maskerForRun(run)
	instances, found, err := collectNodeResults(nodesDir, nodeID, masker)
	if err != nil {
		return WorkflowNodeResponse{}, err
	}
	if !found {
		return WorkflowNodeResponse{}, os.ErrNotExist
	}
	resp.Instances = append(resp.Instances, instances...)
	sort.Slice(resp.Instances, func(i, j int) bool {
		if resp.Instances[i].InstanceID != resp.Instances[j].InstanceID {
			return resp.Instances[i].InstanceID < resp.Instances[j].InstanceID
		}
		ii, ji := -1, -1
		if resp.Instances[i].Index != nil {
			ii = *resp.Instances[i].Index
		}
		if resp.Instances[j].Index != nil {
			ji = *resp.Instances[j].Index
		}
		return ii < ji
	})
	return resp, nil
}

func (m *Manager) WorkflowSummary(runID string) (WorkflowSummaryResponse, error) {
	run, ok := m.WorkflowStatus(runID)
	if !ok {
		return WorkflowSummaryResponse{}, os.ErrNotExist
	}
	summary, err := m.loadRunSummary(run)
	if err != nil {
		return WorkflowSummaryResponse{}, err
	}
	return WorkflowSummaryResponse{RunID: runID, Summary: summary}, nil
}

func (m *Manager) loadRunSummary(run WorkflowRun) (corerun.Summary, error) {
	var summary corerun.Summary
	if run.RunDir == "" {
		return summary, os.ErrNotExist
	}
	data, err := os.ReadFile(filepath.Join(run.RunDir, "summary.json"))
	if err != nil {
		return summary, err
	}
	if err := json.Unmarshal(data, &summary); err != nil {
		return summary, err
	}
	masker := m.maskerForRun(run)
	if masker != nil {
		summary = masker.MaskSummary(summary)
	}
	if len(summary.Timeline) == 0 || len(summary.AgentUsage) == 0 {
		timeline, usage, err := loadRunDiagnostics(run.RunDir)
		if err == nil {
			if len(summary.Timeline) == 0 {
				summary.Timeline = timeline
			}
			if len(summary.AgentUsage) == 0 {
				summary.AgentUsage = usage
			}
		}
	}
	return summary, nil
}

func (m *Manager) WorkflowTimeline(runID string, cursor, limit int) (WorkflowTimelineResponse, error) {
	run, ok := m.WorkflowStatus(runID)
	if !ok {
		return WorkflowTimelineResponse{}, os.ErrNotExist
	}
	if limit <= 0 {
		limit = defaultEventLimit
	}
	if limit > maxEventLimit {
		limit = maxEventLimit
	}
	if cursor < 0 {
		cursor = 0
	}

	summary, err := m.loadRunSummary(run)
	if err == nil && len(summary.Timeline) > 0 {
		entries, nextCursor, hasMore := paginateEntries(summary.Timeline, cursor, limit)
		return WorkflowTimelineResponse{
			RunID:      runID,
			Entries:    entries,
			NextCursor: nextCursor,
			HasMore:    hasMore,
		}, nil
	}

	entries, err := loadRunTimeline(run.RunDir)
	if err != nil {
		return WorkflowTimelineResponse{}, err
	}
	page, nextCursor, hasMore := paginateEntries(entries, cursor, limit)
	return WorkflowTimelineResponse{
		RunID:      runID,
		Entries:    page,
		NextCursor: nextCursor,
		HasMore:    hasMore,
	}, nil
}

func (m *Manager) loadRunTimeline(runDir string) ([]corerun.TimelineEntry, error) {
	return loadRunTimeline(runDir)
}

func (m *Manager) loadRunAgentUsage(runDir string) ([]corerun.AgentUsage, error) {
	return loadRunAgentUsage(runDir)
}

func (m *Manager) loadRunDiagnostics(runDir string) ([]corerun.TimelineEntry, []corerun.AgentUsage, error) {
	return loadRunDiagnostics(runDir)
}

func (m *Manager) WorkflowInspect(runID string) (WorkflowInspectResponse, error) {
	run, ok := m.WorkflowStatus(runID)
	if !ok {
		return WorkflowInspectResponse{}, os.ErrNotExist
	}
	resp := WorkflowInspectResponse{
		RunID:           runID,
		Workflow:        run.Workflow,
		Status:          run.Status,
		StartedAt:       run.StartedAt,
		FinishedAt:      run.FinishedAt,
		ApprovalAt:      run.ApprovalAt,
		CurrentStep:     run.CurrentStep,
		CompletedSteps:  append([]string(nil), run.CompletedSteps...),
		PendingSteps:    append([]string(nil), run.PendingSteps...),
		TotalSteps:      run.TotalSteps,
		Error:           run.Error,
		TerminalError:   run.TerminalError,
		FailureReason:   run.FailureReason,
		ApprovalNodeID:  run.ApprovalNodeID,
		ApprovalMessage: run.ApprovalMessage,
		Tag:             run.Tag,
	}

	summary, err := m.loadRunSummary(run)
	if err == nil {
		if resp.Workflow == "" {
			resp.Workflow = summary.Workflow
		}
		resp.DurationMS = summary.DurationMS
		resp.FailedNodes = summary.FailedNodes
		resp.Retries = summary.Retries
		resp.AgentCalls = summary.AgentCalls
		resp.BashCalls = summary.BashCalls
		resp.FirstError = summary.FirstError
		resp.SlowestNodes = append([]corerun.SlowestNode(nil), summary.SlowestNodes...)
		resp.AgentUsage = append([]corerun.AgentUsage(nil), summary.AgentUsage...)
		resp.ArtifactCount = summary.ArtifactCount
	}

	nodeCount, _ := m.countNodeResults(run.RunDir)
	resp.NodeCount = nodeCount

	if resp.ArtifactCount == 0 {
		artifactCount, _ := m.countArtifacts(run.RunDir)
		resp.ArtifactCount = artifactCount
	}

	return resp, nil
}

func (m *Manager) countNodeResults(runDir string) (int, error) {
	nodesDir := filepath.Join(runDir, "nodes")
	count := 0
	err := filepath.WalkDir(nodesDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if !d.IsDir() && d.Name() == "result.json" {
			count++
		}
		return nil
	})
	return count, err
}

func (m *Manager) countArtifacts(runDir string) (int, error) {
	index, err := m.loadArtifactIndex(runDir)
	if err == nil && len(index) > 0 {
		return len(index), nil
	}
	artifactsDir := filepath.Join(runDir, "artifacts")
	count := 0
	err = filepath.WalkDir(artifactsDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if !d.IsDir() {
			count++
		}
		return nil
	})
	return count, err
}

func (m *Manager) WorkflowPlan(runID string) (WorkflowPlanResponse, error) {
	run, ok := m.WorkflowStatus(runID)
	if !ok {
		return WorkflowPlanResponse{}, os.ErrNotExist
	}
	resp := WorkflowPlanResponse{RunID: runID}
	masker := m.maskerForRun(run)

	if data, err := os.ReadFile(filepath.Join(run.RunDir, "run.json")); err == nil {
		var meta map[string]any
		if err := json.Unmarshal(data, &meta); err == nil {
			resp.Metadata = meta
		}
	}
	if workflow, ok, err := readOptionalTextFile(filepath.Join(run.RunDir, "workflow.yaml")); err == nil && ok {
		if masker != nil {
			workflow = masker.MaskString(workflow)
		}
		resp.Workflow = workflow
	}
	if ok, err := readOptionalJSONFile(filepath.Join(run.RunDir, "normalized.json"), &resp.Normalized); err == nil && ok && masker != nil {
		resp.Normalized = maskMap(*masker, resp.Normalized)
	}
	if ok, err := readOptionalJSONFile(filepath.Join(run.RunDir, "plan.json"), &resp.Plan); err == nil && ok && masker != nil {
		resp.Plan = maskMap(*masker, resp.Plan)
	}
	return resp, nil
}
