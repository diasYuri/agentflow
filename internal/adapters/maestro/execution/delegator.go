package execution

import (
	"context"
	"fmt"
	"strings"

	executionapp "github.com/diasYuri/agentflow/internal/app/execution"
	coreexecution "github.com/diasYuri/agentflow/internal/core/execution"
	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
)

type Delegator struct {
	executions *executionapp.Service
}

func NewDelegator(executions *executionapp.Service) (*Delegator, error) {
	if executions == nil {
		return nil, fmt.Errorf("execution service is required")
	}
	return &Delegator{executions: executions}, nil
}

func (d *Delegator) Delegate(ctx context.Context, task coremaestro.Task, assignment coremaestro.AgentAssignment) (coremaestro.DelegationReference, error) {
	workingDir := strings.TrimSpace(task.WorkingDir)
	if workingDir == "" {
		return coremaestro.DelegationReference{}, fmt.Errorf("task working directory is required for execution delegation")
	}
	value := coreexecution.Execution{Workspace: assignment.Scope, TaskID: task.ID, Priority: task.Priority, Environment: coreexecution.ExecutionEnvironment{WorkingDir: workingDir}}
	if task.Strategy == coremaestro.TaskStrategyWorkflow {
		value.TargetKind, value.RunID = coreexecution.TargetWorkflow, task.TargetRef
	} else {
		value.TargetKind = coreexecution.TargetAgent
	}
	execution, err := d.executions.Enqueue(ctx, value)
	if err != nil {
		return coremaestro.DelegationReference{}, err
	}
	return coremaestro.DelegationReference{ExecutionID: execution.ID}, nil
}

func (d *Delegator) Cancel(ctx context.Context, task coremaestro.Task, assignment coremaestro.AgentAssignment, reference coremaestro.DelegationReference) error {
	if strings.TrimSpace(reference.ExecutionID) == "" {
		return nil
	}
	return d.executions.Cancel(ctx, assignment.Scope, reference.ExecutionID)
}
