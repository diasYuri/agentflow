package execution_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	executionsqlite "github.com/diasYuri/agentflow/internal/adapters/execution/sqlite"
	maestroexecution "github.com/diasYuri/agentflow/internal/adapters/maestro/execution"
	executionapp "github.com/diasYuri/agentflow/internal/app/execution"
	coreexecution "github.com/diasYuri/agentflow/internal/core/execution"
	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

func TestDelegatorEnqueuesAndCancelsProviderNeutralAgentExecution(t *testing.T) {
	ctx := context.Background()
	store, err := executionsqlite.Open(ctx, filepath.Join(t.TempDir(), "execution.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	sequence := 0
	service, err := executionapp.NewService(store, func() string { sequence++; return "execution-" + string(rune('0'+sequence)) }, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	delegator, err := maestroexecution.NewDelegator(service)
	if err != nil {
		t.Fatal(err)
	}
	assignment := coremaestro.AgentAssignment{ID: "assignment-1", Scope: coremaestroScope(), Actor: coremaestro.Actor{ID: "user-1", Kind: coremaestro.ActorUser}, ObjectiveID: "objective-1", PlanID: "plan-1", TaskID: "task-1", Provider: "codex", Status: coremaestro.AssignmentAccepted, CreatedAt: time.Now(), Version: 1}
	task := coremaestro.Task{ID: "task-1", Title: "implement", Strategy: coremaestro.TaskStrategyAgent, WorkingDir: t.TempDir(), Status: coremaestro.TaskAssigned}
	reference, err := delegator.Delegate(ctx, task, assignment)
	if err != nil || reference.ExecutionID == "" {
		t.Fatalf("reference = %#v, err = %v", reference, err)
	}
	execution, err := service.Get(ctx, assignment.Scope, reference.ExecutionID)
	if err != nil || execution.TargetKind != coreexecution.TargetAgent || execution.Status != coreexecution.StatusQueued {
		t.Fatalf("execution = %#v, err = %v", execution, err)
	}
	if err := delegator.Cancel(ctx, task, assignment, reference); err != nil {
		t.Fatal(err)
	}
	execution, err = service.Get(ctx, assignment.Scope, reference.ExecutionID)
	if err != nil || execution.Status != coreexecution.StatusCancelled {
		t.Fatalf("cancelled execution = %#v, err = %v", execution, err)
	}
}

func coremaestroScope() coreworkspace.Context { return coreworkspace.Context{} }
