package daemon

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"

	corerun "github.com/diasYuri/agentflow/internal/core/run"
)

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

type runProgress struct {
	CurrentStep     string
	CompletedSteps  []string
	PendingSteps    []string
	TotalSteps      int
	TerminalError   string
	RecentEvents    []string
	Paused          bool
	PauseReason     string
	ApprovalPending bool
	ApprovalNodeID  string
	ApprovalMessage string
}

func loadProgress(runDir string) (runProgress, error) {
	progress := runProgress{}
	if runDir == "" {
		return progress, os.ErrNotExist
	}
	planPath := filepath.Join(runDir, "plan.json")
	data, err := os.ReadFile(planPath)
	if err != nil {
		return progress, err
	}
	var plan struct {
		Order []string `json:"order"`
	}
	if err := json.Unmarshal(data, &plan); err != nil {
		return progress, err
	}
	progress.TotalSteps = len(plan.Order)
	progress.PendingSteps = append(progress.PendingSteps, plan.Order...)
	completed := map[string]struct{}{}
	checkpointPath := filepath.Join(runDir, "checkpoint.json")
	if data, err := os.ReadFile(checkpointPath); err == nil {
		var checkpoint corerun.Checkpoint
		if err := json.Unmarshal(data, &checkpoint); err == nil {
			for id, result := range checkpoint.Nodes {
				if result.Status == corerun.NodeSuccess || result.Status == corerun.NodeSkipped || result.Status == corerun.NodeFailed || result.Status == corerun.NodeCancelled || result.Status == corerun.NodeTimeout {
					completed[id] = struct{}{}
				}
			}
			if checkpoint.Status == corerun.RunWaitingApproval {
				progress.ApprovalPending = true
			}
			if checkpoint.Approval != nil {
				progress.ApprovalNodeID = checkpoint.Approval.NodeID
				progress.ApprovalMessage = checkpoint.Approval.Message
				if progress.ApprovalNodeID != "" && progress.CurrentStep == "" {
					progress.CurrentStep = progress.ApprovalNodeID
				}
			}
		}
	}
	eventsPath := filepath.Join(runDir, "events.jsonl")
	if lines, err := tailLines(eventsPath, 20); err == nil {
		progress.RecentEvents = lines
	}
	if events, err := loadRunEvents(eventsPath); err == nil {
		for _, event := range events {
			switch event.Type {
			case "node.started", "node.instance.started", "node.ready", "node.expanded":
				if event.NodeID != "" && progress.CurrentStep == "" {
					progress.CurrentStep = event.NodeID
				}
			case "node.skipped", "node.completed", "node.failed", "node.instance.completed", "node.instance.failed":
				if event.NodeID != "" {
					completed[event.NodeID] = struct{}{}
				}
			case "run.pausing":
				if event.Data != nil {
					if reason, _ := event.Data["reason"].(string); reason != "" {
						progress.PauseReason = reason
					}
				}
				if event.NodeID != "" {
					progress.CurrentStep = event.NodeID
				}
			case "run.paused":
				progress.Paused = true
				if event.Data != nil {
					if reason, _ := event.Data["reason"].(string); reason != "" {
						progress.PauseReason = reason
					}
				}
			case "run.wait_approval":
				progress.ApprovalPending = true
				if event.NodeID != "" {
					progress.ApprovalNodeID = event.NodeID
					if progress.CurrentStep == "" {
						progress.CurrentStep = event.NodeID
					}
				}
				if event.Data != nil {
					if message, _ := event.Data["message"].(string); message != "" {
						progress.ApprovalMessage = message
					}
					if nodeID, _ := event.Data["node_id"].(string); nodeID != "" {
						progress.ApprovalNodeID = nodeID
					}
				}
			case "run.resumed":
				progress.Paused = false
				progress.PauseReason = ""
				progress.ApprovalPending = false
				progress.ApprovalNodeID = ""
				progress.ApprovalMessage = ""
			case "run.failed":
				if event.Data != nil {
					if status, _ := event.Data["status"].(string); status != "" {
						progress.TerminalError = status
					}
				}
			}
		}
	}
	progress.CompletedSteps = progress.CompletedSteps[:0]
	progress.PendingSteps = progress.PendingSteps[:0]
	for _, id := range plan.Order {
		if _, ok := completed[id]; ok {
			progress.CompletedSteps = append(progress.CompletedSteps, id)
			continue
		}
		progress.PendingSteps = append(progress.PendingSteps, id)
		if progress.CurrentStep == "" {
			progress.CurrentStep = id
		}
	}
	if progress.ApprovalPending && progress.ApprovalNodeID != "" {
		progress.CurrentStep = progress.ApprovalNodeID
	}
	return progress, nil
}

type jsonlEvent struct {
	Type   string         `json:"type"`
	NodeID string         `json:"node_id"`
	Data   map[string]any `json:"data"`
}

func loadRunEvents(path string) ([]jsonlEvent, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var events []jsonlEvent
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		var event jsonlEvent
		if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
			continue
		}
		events = append(events, event)
	}
	return events, scanner.Err()
}

func tailLines(path string, limit int) ([]string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var lines []string
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
		if len(lines) > limit {
			lines = lines[1:]
		}
	}
	return lines, scanner.Err()
}

func sortedNodeIDs(nodes map[string]corerun.NodeResult) []string {
	ids := make([]string, 0, len(nodes))
	for id := range nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
