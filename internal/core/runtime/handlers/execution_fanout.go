package handlers

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/semaphore"

	corerun "github.com/diasYuri/agentflow/internal/core/run"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

type fanOutRunner func(ctx context.Context, index int, item any, instanceID string) corerun.NodeResult

func (e *Executor) executeFanOut(
	ctx context.Context,
	state *ExecutionState,
	node coreworkflow.NodeSpec,
	items []any,
	localConcurrency int,
	failFast bool,
	cancelResultPath []string,
	finalPath []string,
	instanceEventPath func(index int, instanceID string) []string,
	runItem fanOutRunner,
) corerun.NodeResult {
	local := semaphore.NewWeighted(int64(localConcurrency))
	results := make([]corerun.NodeResult, len(items))
	var wg sync.WaitGroup
	var mu sync.Mutex
	var firstErrorMu sync.Mutex
	var firstErrorTime time.Time
	var firstErrorIndex = len(items)
	var firstErrorMessage string
	cancelCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	for i, item := range items {
		instanceID := fmt.Sprintf("%04d", i)
		if failFast && cancelCtx.Err() != nil {
			results[i] = corerun.NodeResult{RunID: state.runID, NodeID: node.ID, InstanceID: instanceID, Status: corerun.NodeCancelled, Error: cancelCtx.Err().Error(), Path: append([]string(nil), cancelResultPath...)}
			continue
		}
		if err := local.Acquire(cancelCtx, 1); err != nil {
			results[i] = corerun.NodeResult{RunID: state.runID, NodeID: node.ID, InstanceID: instanceID, Status: corerun.NodeCancelled, Error: err.Error(), Path: append([]string(nil), cancelResultPath...)}
			continue
		}
		wg.Add(1)
		go func(index int, item any) {
			defer wg.Done()
			defer local.Release(1)
			instanceID := fmt.Sprintf("%04d", index)
			startedAt := e.now()
			startedEvent := corerun.Event{Type: "node.instance.started", NodeID: node.ID, InstanceID: instanceID}
			if instanceEventPath != nil {
				startedEvent.Path = instanceEventPath(index, instanceID)
			}
			_ = e.emitState(cancelCtx, state, startedEvent)
			state.addTimeline(corerun.TimelineEntry{Timestamp: startedAt, Type: "node.instance.started", NodeID: node.ID, InstanceID: instanceID})
			result := runItem(cancelCtx, index, item, instanceID)
			if isFailure(result.Status) && result.Error != "" {
				state.recordFirstError(result.Error)
			}
			completedAt := e.now()
			completedEvent := corerun.Event{Type: eventForResult("node.instance.completed", "node.instance.failed", result.Status), NodeID: node.ID, InstanceID: instanceID}
			if instanceEventPath != nil {
				completedEvent.Path = instanceEventPath(index, instanceID)
			}
			_ = e.emitState(cancelCtx, state, completedEvent)
			state.addTimeline(corerun.TimelineEntry{
				Timestamp:  completedAt,
				Type:       completedEvent.Type,
				NodeID:     node.ID,
				InstanceID: instanceID,
				DurationMS: result.Duration.Milliseconds(),
			})
			mu.Lock()
			results[index] = result
			if failFast && isFailure(result.Status) {
				cancel()
			}
			mu.Unlock()
			if isFailure(result.Status) && result.Error != "" {
				firstErrorMu.Lock()
				if firstErrorMessage == "" || completedAt.Before(firstErrorTime) || (completedAt.Equal(firstErrorTime) && index < firstErrorIndex) {
					firstErrorTime = completedAt
					firstErrorIndex = index
					firstErrorMessage = result.Error
				}
				firstErrorMu.Unlock()
			}
		}(i, item)
	}
	wg.Wait()
	if firstErrorMessage != "" {
		state.recordFirstError(firstErrorMessage)
	}

	outputs := make([]any, len(results))
	status := corerun.NodeSuccess
	var errs []string
	for i, result := range results {
		outputs[i] = result.Output
		if isFailure(result.Status) {
			status = result.Status
			errs = append(errs, result.Error)
		}
		result.Artifacts = e.saveNodeArtifacts(ctx, state, node, result)
		results[i] = result
		state.set(result.NodeID, result)
		state.recordNodeMetrics(result)
		_ = e.svc.Runs.SaveNodeResult(ctx, state.runID, state.masker.MaskNodeResult(result))
	}
	finalResult := corerun.NodeResult{RunID: state.runID, NodeID: node.ID, Status: status, Outputs: outputs, Error: strings.Join(errs, "; ")}
	if finalPath != nil {
		finalResult.Path = append([]string(nil), finalPath...)
	}
	e.recordNode(ctx, state, node, finalResult)
	return finalResult
}

func (e *Executor) executeMap(ctx context.Context, state *ExecutionState, node coreworkflow.NodeSpec) corerun.NodeResult {
	items, err := e.forEachItems(ctx, state, node)
	if err != nil {
		return corerun.NodeResult{RunID: state.runID, NodeID: node.ID, Status: corerun.NodeFailed, Error: err.Error()}
	}
	if node.MaxItems > 0 && len(items) > node.MaxItems {
		return corerun.NodeResult{RunID: state.runID, NodeID: node.ID, Status: corerun.NodeFailed, Error: fmt.Sprintf("for_each produced %d items, max_items is %d", len(items), node.MaxItems)}
	}
	localConcurrency := node.Concurrency
	if localConcurrency <= 0 {
		localConcurrency = len(items)
	}
	failFast := state.failFast(node)
	expansionData := map[string]any{
		"items":       len(items),
		"concurrency": localConcurrency,
		"fail_fast":   failFast,
	}
	if node.MaxItems > 0 {
		expansionData["max_items"] = node.MaxItems
	}
	_ = e.emitState(ctx, state, corerun.Event{Type: "node.expanded", NodeID: node.ID, Data: expansionData})
	state.addTimeline(corerun.TimelineEntry{Timestamp: e.now(), Type: "node.expanded", NodeID: node.ID})
	childPlan := state.plan.Nodes[node.ID].ChildPlan
	if childPlan == nil {
		return corerun.NodeResult{RunID: state.runID, NodeID: node.ID, Status: corerun.NodeFailed, Error: "map node is missing nested plan", Path: append([]string(nil), state.path...)}
	}
	if len(items) == 0 {
		return corerun.NodeResult{RunID: state.runID, NodeID: node.ID, Status: corerun.NodeSuccess, Outputs: []any{}, Path: append([]string(nil), state.path...)}
	}
	return e.executeFanOut(
		ctx,
		state,
		node,
		items,
		localConcurrency,
		failFast,
		appendPath(state.path, node.ID),
		append([]string(nil), state.path...),
		func(index int, instanceID string) []string {
			return appendPath(state.path, node.ID, instanceID)
		},
		func(ctx context.Context, index int, item any, instanceID string) corerun.NodeResult {
			total := len(items)
			itemPath := appendPath(state.path, node.ID, instanceID)
			childState := state.spawn(*childPlan, itemPath)
			childState.item = item
			childState.index = &index
			childState.total = &total
			err := e.executeNodes(ctx, childState, *childPlan, 0)
			result := corerun.NodeResult{RunID: state.runID, NodeID: node.ID, InstanceID: instanceID, Index: &index, Path: appendPath(state.path, node.ID)}
			if err != nil {
				result.Status = corerun.NodeFailed
				result.Error = err.Error()
				if errors.Is(ctx.Err(), context.DeadlineExceeded) {
					result.Status = corerun.NodeTimeout
				}
			} else {
				result.Status = corerun.NodeSuccess
			}
			if len(childPlan.Order) > 0 {
				last := childPlan.Order[len(childPlan.Order)-1]
				if childResult, ok := childState.results[last]; ok {
					result.Output = resultValue(childResult)
				}
			}
			return result
		},
	)
}

func (e *Executor) executeExpanded(ctx context.Context, state *ExecutionState, node coreworkflow.NodeSpec) corerun.NodeResult {
	items, err := e.forEachItems(ctx, state, node)
	if err != nil {
		return corerun.NodeResult{RunID: state.runID, NodeID: node.ID, Status: corerun.NodeFailed, Error: err.Error()}
	}
	if node.MaxItems > 0 && len(items) > node.MaxItems {
		return corerun.NodeResult{RunID: state.runID, NodeID: node.ID, Status: corerun.NodeFailed, Error: fmt.Sprintf("for_each produced %d items, max_items is %d", len(items), node.MaxItems)}
	}
	localConcurrency := node.Concurrency
	if localConcurrency <= 0 {
		localConcurrency = len(items)
	}
	failFast := state.failFast(node)
	expansionData := map[string]any{
		"items":       len(items),
		"concurrency": localConcurrency,
		"fail_fast":   failFast,
	}
	if node.MaxItems > 0 {
		expansionData["max_items"] = node.MaxItems
	}
	_ = e.emitState(ctx, state, corerun.Event{Type: "node.expanded", NodeID: node.ID, Data: expansionData})
	state.addTimeline(corerun.TimelineEntry{Timestamp: e.now(), Type: "node.expanded", NodeID: node.ID})
	if len(items) == 0 {
		return corerun.NodeResult{RunID: state.runID, NodeID: node.ID, Status: corerun.NodeSuccess, Outputs: []any{}}
	}
	return e.executeFanOut(
		ctx,
		state,
		node,
		items,
		localConcurrency,
		failFast,
		append([]string(nil), state.path...),
		nil,
		nil,
		func(ctx context.Context, index int, item any, instanceID string) corerun.NodeResult {
			total := len(items)
			return e.executeSingle(ctx, state, node, instanceID, &index, &total, item)
		},
	)
}
