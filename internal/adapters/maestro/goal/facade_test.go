package goal_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	maestrogoal "github.com/diasYuri/agentflow/internal/adapters/maestro/goal"
	maestrosqlite "github.com/diasYuri/agentflow/internal/adapters/maestro/sqlite"
	appgoal "github.com/diasYuri/agentflow/internal/app/goal"
	appmaestro "github.com/diasYuri/agentflow/internal/app/maestro"
	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type fakeGoalRunner struct{}

func (fakeGoalRunner) Orchestrate(context.Context, appgoal.Request, appgoal.ResolverTurn) (appgoal.Result, error) {
	return appgoal.Result{RunID: "run-1"}, nil
}

type planner struct{}

func (planner) Plan(context.Context, coremaestro.Objective) ([]coremaestro.Task, error) {
	return []coremaestro.Task{{ID: "task-1", Title: "legacy goal", Status: coremaestro.TaskReady}}, nil
}

func TestFacadeProjectsLegacyGoalIntoControlPlane(t *testing.T) {
	store, err := maestrosqlite.Open(context.Background(), filepath.Join(t.TempDir(), "maestro.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	sequence := 0
	harness, err := appmaestro.NewService(store, planner{}, nil, nil, func() string {
		sequence++
		return string(rune('a' + sequence))
	}, func() time.Time { return time.Now().UTC() })
	if err != nil {
		t.Fatal(err)
	}
	facade := maestrogoal.Facade{Harness: harness, Goal: fakeGoalRunner{}}
	result, err := facade.Orchestrate(context.Background(), appgoal.Request{Goal: "improve testing", Provider: "fake", Model: "test"}, nil)
	if err != nil || result.RunID != "run-1" {
		t.Fatalf("result = %#v, err = %v", result, err)
	}
	events, _, err := store.ReadEvents(context.Background(), coreworkspace.Context{}, "", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) < 5 {
		t.Fatalf("events = %#v", events)
	}
	var assigned bool
	for _, event := range events {
		if event.Type == "assignment.created" && event.Provider == "fake" && event.Model == "test" {
			assigned = true
		}
	}
	if !assigned {
		t.Fatalf("legacy goal assignment missing from %#v", events)
	}
	objective, err := harness.GetObjective(context.Background(), coreworkspace.Context{}, events[0].ObjectiveID)
	if err != nil || objective.Status != coremaestro.ObjectiveCompleted {
		t.Fatalf("objective = %#v, err = %v", objective, err)
	}
	plan, err := harness.GetPlan(context.Background(), coreworkspace.Context{}, objective.PlanID)
	if err != nil || len(plan.Tasks) != 1 || plan.Tasks[0].Status != coremaestro.TaskCompleted {
		t.Fatalf("plan = %#v, err = %v", plan, err)
	}
}
