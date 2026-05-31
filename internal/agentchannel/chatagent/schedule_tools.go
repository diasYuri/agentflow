package chatagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/diasYuri/agentflow/internal/app"
	"github.com/diasYuri/agentflow/internal/workflowctl/schedules"
)

type ScheduleRegistry interface {
	List() ([]app.Schedule, error)
	Add(app.Schedule) (app.Schedule, error)
	Remove(string) error
	Get(string) (app.Schedule, error)
	Update(app.Schedule) error
}

type scheduleDispatcher interface {
	Dispatch(context.Context, app.Schedule) error
}

var newScheduleDispatcher = func() scheduleDispatcher {
	return &execScheduleDispatcher{}
}

type execScheduleDispatcher struct{}

func (d *execScheduleDispatcher) Dispatch(ctx context.Context, schedule app.Schedule) error {
	return (&schedules.ExecDispatcher{}).Dispatch(ctx, schedule)
}

type scheduleListOutput struct {
	Schedules []app.Schedule `json:"schedules"`
}

type scheduleAddInput struct {
	WorkflowRef    string         `json:"workflow_ref"`
	Cron           string         `json:"cron,omitempty"`
	Every          string         `json:"every,omitempty"`
	Inputs         map[string]any `json:"inputs,omitempty"`
	Vars           map[string]any `json:"vars,omitempty"`
	MaxConcurrency int            `json:"max_concurrency,omitempty"`
	WorkingDir     string         `json:"working_dir,omitempty"`
	CodexPath      string         `json:"codex_path,omitempty"`
	ClaudePath     string         `json:"claude_path,omitempty"`
	PiPath         string         `json:"pi_path,omitempty"`
	LogFormat      string         `json:"log_format,omitempty"`
	EventsJSONL    string         `json:"events_jsonl,omitempty"`
	Tag            string         `json:"tag,omitempty"`
}

type scheduleAddOutput struct {
	Schedule app.Schedule `json:"schedule"`
}

type scheduleRemoveInput struct {
	ID string `json:"id"`
}

type scheduleRemoveOutput struct {
	Schedule app.Schedule `json:"schedule"`
}

type scheduleTickOutput struct {
	Dispatched []app.Schedule `json:"dispatched"`
}

func newScheduleListTool(env *ToolEnvironment) Tool {
	invoke := func(ctx context.Context, raw json.RawMessage) (any, error) {
		var in struct{}
		if err := decodeToolInput(raw, &in); err != nil {
			return nil, err
		}
		if env.Schedules == nil {
			return nil, errors.New("schedule registry is not configured")
		}
		schedulesList, err := env.Schedules.List()
		if err != nil {
			return nil, fmt.Errorf("list schedules: %w", err)
		}
		return scheduleListOutput{Schedules: schedulesList}, nil
	}
	return Tool{
		Name:        "agentflow.schedule_list",
		Description: "List configured workflow schedules.",
		Parameters: map[string]any{
			"type":                 "object",
			"properties":           map[string]any{},
			"additionalProperties": false,
		},
		Invoke: invoke,
	}
}

func newScheduleAddTool(env *ToolEnvironment) Tool {
	invoke := func(ctx context.Context, raw json.RawMessage) (any, error) {
		if env.Schedules == nil {
			return nil, errors.New("schedule registry is not configured")
		}
		var in scheduleAddInput
		if err := decodeToolInput(raw, &in); err != nil {
			return nil, err
		}
		workflowRef := strings.TrimSpace(in.WorkflowRef)
		if workflowRef == "" {
			return nil, errors.New("workflow_ref is required")
		}
		if strings.TrimSpace(in.Cron) == "" && strings.TrimSpace(in.Every) == "" {
			return nil, errors.New("either cron or every is required")
		}

		resolvedRef, err := schedules.ResolveWorkflowRef(ctx, workflowRef, env.ProjectPath)
		if err != nil {
			return nil, err
		}
		workingDir := strings.TrimSpace(in.WorkingDir)
		if workingDir == "" {
			workingDir = strings.TrimSpace(env.ProjectPath)
		}
		workingDir, err = schedules.ResolveWorkingDir(workingDir)
		if err != nil {
			return nil, err
		}
		schedule, err := schedules.BuildSpec(schedules.SpecParams{
			WorkflowRef:    resolvedRef,
			WorkingDir:     workingDir,
			Cron:           in.Cron,
			Every:          in.Every,
			Inputs:         in.Inputs,
			Vars:           in.Vars,
			MaxConcurrency: in.MaxConcurrency,
			CodexPath:      in.CodexPath,
			ClaudePath:     in.ClaudePath,
			PiPath:         in.PiPath,
			LogFormat:      in.LogFormat,
			EventsJSONL:    in.EventsJSONL,
			Tag:            in.Tag,
		})
		if err != nil {
			return nil, err
		}
		stored, err := env.Schedules.Add(schedule)
		if err != nil {
			return nil, fmt.Errorf("add schedule: %w", err)
		}
		return scheduleAddOutput{Schedule: stored}, nil
	}
	return Tool{
		Name:        "agentflow.schedule_add",
		Description: "Create a workflow schedule. Provide exactly one of cron or every.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"workflow_ref":    map[string]any{"type": "string"},
				"cron":            map[string]any{"type": "string"},
				"every":           map[string]any{"type": "string"},
				"inputs":          map[string]any{"type": "object"},
				"vars":            map[string]any{"type": "object"},
				"max_concurrency": map[string]any{"type": "integer"},
				"working_dir":     map[string]any{"type": "string"},
				"codex_path":      map[string]any{"type": "string"},
				"claude_path":     map[string]any{"type": "string"},
				"pi_path":         map[string]any{"type": "string"},
				"log_format":      map[string]any{"type": "string"},
				"events_jsonl":    map[string]any{"type": "string"},
				"tag":             map[string]any{"type": "string"},
			},
			"required":             []string{"workflow_ref"},
			"additionalProperties": false,
		},
		Invoke: invoke,
	}
}

func newScheduleRemoveTool(env *ToolEnvironment) Tool {
	invoke := func(ctx context.Context, raw json.RawMessage) (any, error) {
		var in scheduleRemoveInput
		if err := decodeToolInput(raw, &in); err != nil {
			return nil, err
		}
		if env.Schedules == nil {
			return nil, errors.New("schedule registry is not configured")
		}
		id := strings.TrimSpace(in.ID)
		if id == "" {
			return nil, errors.New("id is required")
		}
		schedule, err := env.Schedules.Get(id)
		if err != nil {
			return nil, fmt.Errorf("get schedule %s: %w", id, err)
		}
		if err := env.Schedules.Remove(id); err != nil {
			return nil, fmt.Errorf("remove schedule %s: %w", id, err)
		}
		return scheduleRemoveOutput{Schedule: schedule}, nil
	}
	return Tool{
		Name:        "agentflow.schedule_remove",
		Description: "Remove a workflow schedule by id.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id": map[string]any{"type": "string"},
			},
			"required":             []string{"id"},
			"additionalProperties": false,
		},
		Invoke: invoke,
	}
}

func newScheduleTickTool(env *ToolEnvironment) Tool {
	invoke := func(ctx context.Context, raw json.RawMessage) (any, error) {
		var in struct{}
		if err := decodeToolInput(raw, &in); err != nil {
			return nil, err
		}
		if env.Schedules == nil {
			return nil, errors.New("schedule registry is not configured")
		}
		dispatched, err := schedules.DispatchDue(ctx, env.Schedules, newScheduleDispatcher())
		if err != nil {
			return nil, err
		}
		return scheduleTickOutput{Dispatched: dispatched}, nil
	}
	return Tool{
		Name:        "agentflow.schedule_tick",
		Description: "Dispatch all due workflow schedules now.",
		Parameters: map[string]any{
			"type":                 "object",
			"properties":           map[string]any{},
			"additionalProperties": false,
		},
		Invoke: invoke,
	}
}
