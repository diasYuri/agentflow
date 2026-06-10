package daemon

import (
	"encoding/json"
	"os"
	"time"

	corerun "github.com/diasYuri/agentflow/internal/core/run"
)

func readJSONFile(path string, value any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, value)
}

func writeJSONFile(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func updateSummaryFile(path string, status corerun.RunStatus, finishedAt time.Time) error {
	var summary corerun.Summary
	if err := readJSONFile(path, &summary); err != nil {
		return err
	}
	summary.Status = status
	summary.FinishedAt = finishedAt
	if !summary.StartedAt.IsZero() && !finishedAt.IsZero() {
		summary.DurationMS = finishedAt.Sub(summary.StartedAt).Milliseconds()
	}
	return writeJSONFile(path, summary)
}
