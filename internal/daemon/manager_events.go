package daemon

import (
	"bufio"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"

	corerun "github.com/diasYuri/agentflow/internal/core/run"
)

func (m *Manager) WorkflowLogs(runID string) ([]string, error) {
	logMemStats(m.logger, "WorkflowLogs start", slog.String("run_id", runID))
	defer func() {
		logMemStats(m.logger, "WorkflowLogs end", slog.String("run_id", runID))
	}()
	run, ok := m.WorkflowStatus(runID)
	if !ok {
		return nil, os.ErrNotExist
	}
	file, err := os.Open(filepath.Join(run.RunDir, "events.jsonl"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []string{}, nil
		}
		return nil, err
	}
	defer file.Close()
	var lines []string
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	return lines, scanner.Err()
}

func (m *Manager) WorkflowEvents(runID string, cursor int, limit int) (WorkflowEventsResponse, error) {
	logMemStats(m.logger, "WorkflowEvents start", slog.String("run_id", runID), slog.Int("cursor", cursor), slog.Int("limit", limit))
	defer func() {
		logMemStats(m.logger, "WorkflowEvents end", slog.String("run_id", runID))
	}()
	if limit <= 0 {
		limit = defaultEventLimit
	}
	if limit > maxEventLimit {
		limit = maxEventLimit
	}
	if cursor < 0 {
		cursor = 0
	}

	run, ok := m.workflowRunSnapshot(runID)
	if !ok {
		return WorkflowEventsResponse{}, os.ErrNotExist
	}

	response := WorkflowEventsResponse{
		RunID:      runID,
		NextCursor: cursor,
		Events:     make([]WorkflowEventDTO, 0, limit),
	}

	eventsPath := filepath.Join(run.RunDir, "events.jsonl")
	file, err := os.Open(eventsPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return response, nil
		}
		return WorkflowEventsResponse{}, err
	}
	defer file.Close()

	var masker *corerun.SecretMasker
	if run.Request != nil && len(run.Request.Vars) > 0 {
		m := corerun.NewSecretMasker(run.Request.Vars)
		masker = &m
	}

	scanner := bufio.NewScanner(file)
	const maxCapacity = 1024 * 1024
	buf := make([]byte, maxCapacity)
	scanner.Buffer(buf, maxCapacity)

	lineIndex := 0
	collected := 0

	for scanner.Scan() {
		if lineIndex < cursor {
			lineIndex++
			continue
		}

		if collected >= limit {
			response.HasMore = true
			response.NextCursor = lineIndex
			break
		}

		line := scanner.Bytes()
		var event corerun.Event
		if err := json.Unmarshal(line, &event); err != nil {
			lineIndex++
			response.NextCursor = lineIndex
			continue
		}

		if masker != nil {
			event = masker.MaskEvent(event)
		}

		dto := WorkflowEventDTO{
			Cursor:     lineIndex,
			Timestamp:  event.Timestamp,
			RunID:      event.RunID,
			Type:       event.Type,
			NodeID:     event.NodeID,
			InstanceID: event.InstanceID,
			Path:       event.Path,
			Attempt:    event.Attempt,
			Data:       event.Data,
		}
		response.Events = append(response.Events, dto)
		collected++
		lineIndex++
		response.NextCursor = lineIndex
	}

	if err := scanner.Err(); err != nil {
		return WorkflowEventsResponse{}, err
	}

	return response, nil
}
