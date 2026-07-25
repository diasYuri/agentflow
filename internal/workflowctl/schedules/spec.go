package schedules

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/diasYuri/agentflow/internal/app"
)

// SpecParams holds all fields needed to build a schedule specification.
type SpecParams struct {
	WorkspaceID    string
	ProjectID      string
	ProjectName    string
	WorkflowRef    string
	WorkingDir     string
	Cron           string
	Every          string
	Inputs         map[string]any
	Vars           map[string]any
	MaxConcurrency int
	CodexPath      string
	ClaudePath     string
	PiPath         string
	OpencodePath   string
	LogFormat      string
	EventsJSONL    string
	Tag            string
}

// BuildSpec validates the parameters and returns a fully populated Schedule.
func BuildSpec(params SpecParams) (app.Schedule, error) {
	now := time.Now().UTC()
	schedule := app.Schedule{
		ID:             NewID(),
		WorkspaceID:    strings.TrimSpace(params.WorkspaceID),
		ProjectID:      strings.TrimSpace(params.ProjectID),
		ProjectName:    strings.TrimSpace(params.ProjectName),
		WorkflowRef:    params.WorkflowRef,
		Inputs:         params.Inputs,
		Vars:           params.Vars,
		MaxConcurrency: params.MaxConcurrency,
		WorkingDir:     strings.TrimSpace(params.WorkingDir),
		CodexPath:      strings.TrimSpace(params.CodexPath),
		ClaudePath:     strings.TrimSpace(params.ClaudePath),
		PiPath:         strings.TrimSpace(params.PiPath),
		OpencodePath:   strings.TrimSpace(params.OpencodePath),
		LogFormat:      strings.TrimSpace(params.LogFormat),
		EventsJSONL:    strings.TrimSpace(params.EventsJSONL),
		Tag:            strings.TrimSpace(params.Tag),
		CreatedAt:      now,
		UpdatedAt:      now,
		Enabled:        true,
	}
	cron := strings.TrimSpace(params.Cron)
	every := strings.TrimSpace(params.Every)
	if cron != "" && every != "" {
		return app.Schedule{}, fmt.Errorf("cron and every are mutually exclusive")
	}
	switch {
	case cron != "":
		if err := ValidateExpression(params.Cron); err != nil {
			return app.Schedule{}, err
		}
		schedule.ScheduleType = "cron"
		schedule.Cron = NormalizeExpression(params.Cron)
	case every != "":
		duration, err := time.ParseDuration(strings.TrimSpace(params.Every))
		if err != nil {
			return app.Schedule{}, fmt.Errorf("parse every duration %q: %w", params.Every, err)
		}
		if duration < time.Minute {
			return app.Schedule{}, fmt.Errorf("every must be at least 1m")
		}
		schedule.ScheduleType = "every"
		schedule.Every = duration.String()
		schedule.NextRunAt = CeilMinute(now.Add(duration))
	default:
		return app.Schedule{}, fmt.Errorf("either cron or every is required")
	}
	return schedule, nil
}

// RunArgs builds the CLI argument slice for running a scheduled workflow.
func RunArgs(schedule app.Schedule) ([]string, error) {
	args := []string{"workflow", "run", "-it", schedule.WorkflowRef}
	switch schedule.ScheduleType {
	case "cron", "every":
	default:
		return nil, fmt.Errorf("unsupported schedule type %q", schedule.ScheduleType)
	}
	if schedule.Tag != "" {
		args = append(args, "--tag", schedule.Tag)
	}
	if schedule.WorkspaceID != "" && schedule.WorkspaceID != "default" {
		args = append(args, "--workspace", schedule.WorkspaceID)
	}
	if schedule.ProjectName != "" {
		args = append(args, "--project", schedule.ProjectName)
	}
	if schedule.WorkingDir != "" {
		args = append(args, "--working-dir", schedule.WorkingDir)
	}
	if schedule.MaxConcurrency > 0 {
		args = append(args, "--max-concurrency", strconv.Itoa(schedule.MaxConcurrency))
	}
	if schedule.CodexPath != "" {
		args = append(args, "--codex-path", schedule.CodexPath)
	}
	if schedule.ClaudePath != "" {
		args = append(args, "--claude-path", schedule.ClaudePath)
	}
	if schedule.PiPath != "" {
		args = append(args, "--pi-path", schedule.PiPath)
	}
	if schedule.OpencodePath != "" {
		args = append(args, "--opencode-path", schedule.OpencodePath)
	}
	if schedule.LogFormat != "" {
		args = append(args, "--log-format", schedule.LogFormat)
	}
	if schedule.EventsJSONL != "" {
		args = append(args, "--events-jsonl", schedule.EventsJSONL)
	}
	for _, kv := range FlattenMap("--input", schedule.Inputs) {
		args = append(args, kv...)
	}
	for _, kv := range FlattenMap("--var", schedule.Vars) {
		args = append(args, kv...)
	}
	return args, nil
}

// FlattenMap converts a map into sorted "--flag key=value" argument pairs.
func FlattenMap(flag string, values map[string]any) [][]string {
	if len(values) == 0 {
		return nil
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([][]string, 0, len(keys))
	for _, key := range keys {
		out = append(out, []string{flag, fmt.Sprintf("%s=%s", key, FormatValue(values[key]))})
	}
	return out
}

// FormatValue converts an arbitrary value to its string representation.
func FormatValue(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case fmt.Stringer:
		return v.String()
	case bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64,
		float32, float64:
		return fmt.Sprint(v)
	default:
		return MustJSON(value)
	}
}

// MustJSON marshals a value to JSON, falling back to Sprintf on error.
func MustJSON(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprint(value)
	}
	return string(data)
}

// CeilMinute rounds a time up to the next whole minute.
func CeilMinute(t time.Time) time.Time {
	t = t.UTC()
	ceil := t.Truncate(time.Minute)
	if !ceil.Equal(t) {
		ceil = ceil.Add(time.Minute)
	}
	return ceil
}
