package daemon

import (
	"bufio"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	corerun "github.com/diasYuri/agentflow/internal/core/run"
)

func artifactToDTO(a corerun.Artifact) WorkflowArtifactDTO {
	return WorkflowArtifactDTO{
		ID:           a.ID,
		Name:         a.Name,
		Path:         a.ID,
		Size:         a.SizeBytes,
		ContentType:  a.MediaType,
		RunID:        a.RunID,
		NodeID:       a.NodeID,
		InstanceID:   a.InstanceID,
		RelativePath: a.RelativePath,
		MediaType:    a.MediaType,
		SizeBytes:    a.SizeBytes,
		CreatedAt:    a.CreatedAt,
		Kind:         a.Kind,
		Description:  a.Description,
	}
}

func nodeResultToDTO(result corerun.NodeResult) WorkflowNodeResultDTO {
	dto := WorkflowNodeResultDTO{
		NodeID:     result.NodeID,
		InstanceID: result.InstanceID,
		Path:       result.Path,
		Index:      result.Index,
		Status:     string(result.Status),
		Output:     result.Output,
		Outputs:    result.Outputs,
		Stdout:     result.Stdout,
		Stderr:     result.Stderr,
		Error:      result.Error,
		ExitCode:   result.ExitCode,
		Attempts:   result.Attempts,
	}
	if result.Duration > 0 {
		dto.Duration = result.Duration.Milliseconds()
	}
	return dto
}

func collectNodeResults(nodesDir, nodeID string, masker *corerun.SecretMasker) ([]WorkflowNodeResultDTO, bool, error) {
	results := make([]WorkflowNodeResultDTO, 0)
	found := false
	err := filepath.WalkDir(nodesDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() || d.Name() != "result.json" {
			return nil
		}
		if isSymlink(path) {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var result corerun.NodeResult
		if err := json.Unmarshal(data, &result); err != nil {
			return nil
		}
		if nodeID != "" && result.NodeID != nodeID {
			return nil
		}
		if masker != nil {
			result = masker.MaskNodeResult(result)
		}
		results = append(results, nodeResultToDTO(result))
		found = true
		return nil
	})
	return results, found, err
}

func scanRunEvents(runDir string, handle func(corerun.Event) error) error {
	eventsPath := filepath.Join(runDir, "events.jsonl")
	file, err := os.Open(eventsPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	const maxCapacity = 1024 * 1024
	buf := make([]byte, maxCapacity)
	scanner.Buffer(buf, maxCapacity)

	for scanner.Scan() {
		var event corerun.Event
		if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
			continue
		}
		if err := handle(event); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func paginateEntries[T any](entries []T, cursor, limit int) ([]T, int, bool) {
	total := len(entries)
	if cursor > total {
		cursor = total
	}
	end := cursor + limit
	hasMore := false
	if end > total {
		end = total
	} else {
		hasMore = true
	}
	return append([]T(nil), entries[cursor:end]...), end, hasMore
}

func numericValue(value any) (int64, bool) {
	switch v := value.(type) {
	case float64:
		return int64(v), true
	case float32:
		return int64(v), true
	case int:
		return int64(v), true
	case int64:
		return v, true
	case json.Number:
		n, err := v.Int64()
		if err == nil {
			return n, true
		}
	}
	return 0, false
}

func floatValue(value any) (float64, bool) {
	switch v := value.(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case json.Number:
		n, err := v.Float64()
		if err == nil {
			return n, true
		}
	}
	return 0, false
}

func maskMap(masker corerun.SecretMasker, value map[string]any) map[string]any {
	if value == nil {
		return nil
	}
	out := make(map[string]any, len(value))
	for key, item := range value {
		out[key] = masker.MaskValue(item)
	}
	return out
}

func loadRunTimeline(runDir string) ([]corerun.TimelineEntry, error) {
	entries := make([]corerun.TimelineEntry, 0, defaultEventLimit)
	err := scanRunEvents(runDir, func(event corerun.Event) error {
		entries = append(entries, corerun.TimelineEntry{
			Timestamp:  event.Timestamp,
			Type:       event.Type,
			NodeID:     event.NodeID,
			InstanceID: event.InstanceID,
			Attempt:    event.Attempt,
		})
		return nil
	})
	return entries, err
}

func loadRunAgentUsage(runDir string) ([]corerun.AgentUsage, error) {
	usage := make([]corerun.AgentUsage, 0)
	err := scanRunEvents(runDir, func(event corerun.Event) error {
		if event.Type != "agent.usage" {
			return nil
		}
		entry := corerun.AgentUsage{}
		if provider, ok := event.Data["provider"].(string); ok {
			entry.Provider = provider
		}
		if model, ok := event.Data["model"].(string); ok {
			entry.Model = model
		}
		if inputTokens, ok := numericValue(event.Data["input_tokens"]); ok {
			entry.InputTokens = inputTokens
		}
		if outputTokens, ok := numericValue(event.Data["output_tokens"]); ok {
			entry.OutputTokens = outputTokens
		}
		if totalTokens, ok := numericValue(event.Data["total_tokens"]); ok {
			entry.TotalTokens = totalTokens
		}
		if costUSD, ok := floatValue(event.Data["cost_usd"]); ok {
			entry.CostUSD = costUSD
		}
		usage = append(usage, entry)
		return nil
	})
	return usage, err
}

func loadRunDiagnostics(runDir string) ([]corerun.TimelineEntry, []corerun.AgentUsage, error) {
	timeline, err := loadRunTimeline(runDir)
	if err != nil {
		return nil, nil, err
	}
	usage, err := loadRunAgentUsage(runDir)
	if err != nil {
		return nil, nil, err
	}
	return timeline, usage, nil
}

func readOptionalJSONFile(path string, dst any) (bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return false, err
	}
	return true, nil
}

func readOptionalTextFile(path string) (string, bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, nil
		}
		return "", false, err
	}
	return string(data), true, nil
}
