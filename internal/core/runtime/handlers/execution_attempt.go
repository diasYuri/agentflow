package handlers

import (
	"context"
	"errors"
	"time"

	corerun "github.com/diasYuri/agentflow/internal/core/run"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

func (e *Executor) executeSingle(ctx context.Context, state *ExecutionState, node coreworkflow.NodeSpec, instanceID string, index *int, total *int, item any) corerun.NodeResult {
	attempts := 1 + effectiveRetries(state.plan.Workflow, node)
	var last corerun.NodeResult
	for attempt := 1; attempt <= attempts; attempt++ {
		if attempt > 1 {
			delay := time.Duration(attempt-1) * 250 * time.Millisecond
			state.incrementRetries()
			_ = e.emitState(ctx, state, corerun.Event{
				Type:       "node.retrying",
				NodeID:     node.ID,
				InstanceID: instanceID,
				Attempt:    attempt,
				Data: map[string]any{
					"attempt":         attempt,
					"max_attempts":    attempts,
					"retry":           attempt - 1,
					"max_retries":     attempts - 1,
					"delay_ms":        delay.Milliseconds(),
					"previous_status": last.Status,
					"previous_error":  last.Error,
				},
			})
			state.addTimeline(corerun.TimelineEntry{Timestamp: e.now(), Type: "node.retrying", NodeID: node.ID, InstanceID: instanceID, Attempt: attempt})
			_ = e.saveCheckpoint(ctx, state, true, state.cursor, "", "")
			time.Sleep(delay)
		}
		last = e.executeAttempt(ctx, state, node, instanceID, index, total, item, attempt)
		last.Attempts = attempt
		if !isFailure(last.Status) {
			return last
		}
	}
	return last
}

func (e *Executor) executeAttempt(ctx context.Context, state *ExecutionState, node coreworkflow.NodeSpec, instanceID string, index *int, total *int, item any, attempt int) corerun.NodeResult {
	timeout := effectiveTimeout(state.plan.Workflow, node)
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
		defer cancel()
	}
	if err := state.global.Acquire(ctx, 1); err != nil {
		return corerun.NodeResult{RunID: state.runID, NodeID: node.ID, InstanceID: instanceID, Index: index, Status: corerun.NodeCancelled, Error: err.Error()}
	}
	defer state.global.Release(1)

	start := e.now()
	eventType := "node.started"
	if instanceID != "" {
		eventType = "node.instance.started"
	}
	_ = e.emitState(ctx, state, corerun.Event{Type: eventType, NodeID: node.ID, InstanceID: instanceID, Attempt: attempt})
	state.addTimeline(corerun.TimelineEntry{Timestamp: start, Type: eventType, NodeID: node.ID, InstanceID: instanceID, Attempt: attempt})
	result := corerun.NodeResult{RunID: state.runID, NodeID: node.ID, InstanceID: instanceID, Index: index, Path: append([]string(nil), state.path...)}
	output, status, err := e.dispatch(ctx, state, node, instanceID, index, total, item, attempt)
	result.Duration = e.now().Sub(start)
	result.Status = status
	result.Output = output.Output
	result.Stdout = output.Stdout
	result.Stderr = output.Stderr
	result.ExitCode = output.ExitCode
	if err == nil && status == corerun.NodeSuccess && len(node.Outputs) > 0 {
		declaredOutputs, outputErr := materializeDeclaredOutputs(node, output.Output)
		if outputErr != nil {
			err = outputErr
			status = corerun.NodeFailed
		} else {
			result.DeclaredOutputs = declaredOutputs
		}
	}
	if err != nil {
		result.Status = status
		result.Error = err.Error()
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			result.Status = corerun.NodeTimeout
		} else if errors.Is(ctx.Err(), context.Canceled) {
			result.Status = corerun.NodeCancelled
		}
	}
	completedEventType := eventForResult("node.completed", "node.failed", result.Status)
	_ = e.emitState(ctx, state, corerun.Event{Type: completedEventType, NodeID: node.ID, InstanceID: instanceID, Attempt: attempt})
	state.addTimeline(corerun.TimelineEntry{Timestamp: e.now(), Type: completedEventType, NodeID: node.ID, InstanceID: instanceID, Attempt: attempt, DurationMS: result.Duration.Milliseconds()})
	return result
}
