package handlers

import (
	"context"
	"errors"
	"fmt"

	corerun "github.com/diasYuri/agentflow/internal/core/run"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

func (e *Executor) executeNodes(ctx context.Context, state *ExecutionState, plan coreworkflow.ExecutionPlan, startCursor int) error {
	indexByID := make(map[string]int, len(plan.Order))
	for i, nodeID := range plan.Order {
		indexByID[nodeID] = i
	}
	if startCursor < 0 || startCursor > len(plan.Order) {
		return fmt.Errorf("checkpoint cursor %d is outside execution plan", startCursor)
	}
	for pc := startCursor; pc < len(plan.Order); {
		if err := ctx.Err(); err != nil {
			return err
		}
		if state.pause != nil && state.pause.Requested() {
			return e.pauseManual(ctx, state, pc)
		}
		state.cursor = pc
		if err := e.saveCheckpoint(ctx, state, true, pc, "", ""); err != nil {
			return err
		}
		nodeID := plan.Order[pc]
		node := plan.Nodes[nodeID].Spec
		if state.failed && !node.ContinueOnError {
			state.set(nodeID, corerun.NodeResult{RunID: state.runID, NodeID: nodeID, Status: corerun.NodeSkipped, Error: "run already failed", Path: append([]string(nil), state.path...)})
			state.addTimeline(corerun.TimelineEntry{Timestamp: e.now(), Type: "node.skipped", NodeID: nodeID})
			pc++
			_ = e.saveCheckpoint(ctx, state, true, pc, "", "")
			continue
		}
		if err := state.dependenciesReady(node); err != nil {
			state.set(nodeID, corerun.NodeResult{RunID: state.runID, NodeID: nodeID, Status: corerun.NodeSkipped, Error: err.Error(), Path: append([]string(nil), state.path...)})
			state.addTimeline(corerun.TimelineEntry{Timestamp: e.now(), Type: "node.skipped", NodeID: nodeID})
			pc++
			_ = e.saveCheckpoint(ctx, state, true, pc, "", "")
			continue
		}
		ok, err := coreworkflow.EvalBool(node.When, state.evalContext(state.index, state.total, state.item))
		if err != nil {
			result := corerun.NodeResult{RunID: state.runID, NodeID: nodeID, Status: corerun.NodeFailed, Error: err.Error(), Path: append([]string(nil), state.path...)}
			e.recordNode(ctx, state, node, result)
			if !node.ContinueOnError {
				if plan.Workflow.Execution.PauseWhenFail {
					return e.pauseOnFailure(ctx, state, pc, nodeID)
				}
				return fmt.Errorf("node %q when failed: %w", nodeID, err)
			}
			pc++
			_ = e.saveCheckpoint(ctx, state, true, pc, "", "")
			continue
		}
		if !ok {
			result := corerun.NodeResult{RunID: state.runID, NodeID: nodeID, Status: corerun.NodeSkipped, Path: append([]string(nil), state.path...)}
			e.recordNode(ctx, state, node, result)
			_ = e.emitState(ctx, state, corerun.Event{Type: "node.skipped", NodeID: nodeID})
			state.addTimeline(corerun.TimelineEntry{Timestamp: e.now(), Type: "node.skipped", NodeID: nodeID})
			pc++
			_ = e.saveCheckpoint(ctx, state, true, pc, "", "")
			continue
		}
		_ = e.emitState(ctx, state, corerun.Event{Type: "node.ready", NodeID: nodeID})
		if node.Kind == coreworkflow.NodeKindApproval {
			if err := e.requestApproval(ctx, state, pc, node); err != nil {
				if errors.Is(err, errRunWaitingApproval) {
					return err
				}
				result := corerun.NodeResult{RunID: state.runID, NodeID: nodeID, Status: corerun.NodeFailed, Error: err.Error(), Path: append([]string(nil), state.path...)}
				e.recordNode(ctx, state, node, result)
				if !node.ContinueOnError {
					if plan.Workflow.Execution.PauseWhenFail {
						return e.pauseOnFailure(ctx, state, pc, nodeID)
					}
					return fmt.Errorf("node %q approval failed: %w", nodeID, err)
				}
				pc++
				_ = e.saveCheckpoint(ctx, state, true, pc, "", "")
				continue
			}
			return errRunWaitingApproval
		}
		result := e.executeNode(ctx, state, node)
		e.recordNode(ctx, state, node, result)
		if state.root().pauseOnUnhealthyNode == nodeID {
			return e.pauseOnUnhealthyProvider(ctx, state, pc, nodeID)
		}
		if state.pause != nil && state.pause.Requested() {
			return e.pauseManual(ctx, state, pc)
		}
		if isFailure(result.Status) && !node.ContinueOnError {
			if plan.Workflow.Execution.PauseWhenFail {
				return e.pauseOnFailure(ctx, state, pc, nodeID)
			}
			return fmt.Errorf("node %q failed: %s", nodeID, result.Error)
		}
		if node.GoToIf != nil {
			jump, jumpErr := e.resolveGoToIf(node, state, indexByID)
			if jumpErr != nil {
				failedResult := result
				failedResult.Status = corerun.NodeFailed
				failedResult.Error = jumpErr.Error()
				e.recordNode(ctx, state, node, failedResult)
				if !node.ContinueOnError {
					if plan.Workflow.Execution.PauseWhenFail {
						return e.pauseOnFailure(ctx, state, pc, nodeID)
					}
					return fmt.Errorf("node %q go_to_if failed: %w", nodeID, jumpErr)
				}
				pc++
				_ = e.saveCheckpoint(ctx, state, true, pc, "", "")
				continue
			}
			if jump >= 0 {
				pc = jump
				_ = e.saveCheckpoint(ctx, state, true, pc, "", "")
				continue
			}
		}
		pc++
		_ = e.saveCheckpoint(ctx, state, true, pc, "", "")
	}
	return nil
}

func (e *Executor) pauseOnFailure(ctx context.Context, state *ExecutionState, cursor int, nodeID string) error {
	root := state.root()
	root.pauseReason = corerun.PauseReasonPauseWhenFail
	_ = e.emitState(ctx, state, corerun.Event{Type: "run.pausing", NodeID: nodeID, Data: map[string]any{"reason": corerun.PauseReasonPauseWhenFail}})
	if err := e.saveCheckpoint(ctx, state, true, cursor, nodeID, corerun.PauseReasonPauseWhenFail); err != nil {
		return err
	}
	return errRunPaused
}

func (e *Executor) pauseOnUnhealthyProvider(ctx context.Context, state *ExecutionState, cursor int, nodeID string) error {
	root := state.root()
	root.pauseReason = corerun.PauseReasonUnhealthyProvider
	root.pauseOnUnhealthyNode = ""
	_ = e.emitState(ctx, state, corerun.Event{Type: "run.pausing", NodeID: nodeID, Data: map[string]any{"reason": corerun.PauseReasonUnhealthyProvider}})
	if err := e.saveCheckpoint(ctx, state, true, cursor, nodeID, corerun.PauseReasonUnhealthyProvider); err != nil {
		return err
	}
	return errRunPaused
}

func (e *Executor) pauseManual(ctx context.Context, state *ExecutionState, cursor int) error {
	root := state.root()
	root.pauseReason = corerun.PauseReasonManual
	_ = e.emitState(ctx, state, corerun.Event{Type: "run.pausing", Data: map[string]any{"reason": corerun.PauseReasonManual, "cursor": cursor}})
	if err := e.saveCheckpoint(ctx, state, true, cursor, "", corerun.PauseReasonManual); err != nil {
		return err
	}
	return errRunPaused
}

func (e *Executor) requestApproval(ctx context.Context, state *ExecutionState, cursor int, node coreworkflow.NodeSpec) error {
	message, err := coreworkflow.RenderTemplate(node.Message, state.evalContext(state.index, state.total, state.item))
	if err != nil {
		return err
	}
	state.approvalNodeID = node.ID
	state.approvalMessage = message
	approval := corerun.ApprovalCheckpoint{NodeID: node.ID, Message: message}
	eventData := map[string]any{
		"node_id": node.ID,
		"message": message,
	}
	_ = e.emitState(ctx, state, corerun.Event{Type: "run.wait_approval", NodeID: node.ID, Data: eventData})
	_ = e.emitState(ctx, state, corerun.Event{Type: "node.approval.requested", NodeID: node.ID, Data: eventData})
	state.addTimeline(corerun.TimelineEntry{Timestamp: e.now(), Type: "run.wait_approval", NodeID: node.ID})
	if err := e.saveApprovalCheckpoint(ctx, state, cursor+1, approval); err != nil {
		return err
	}
	return errRunWaitingApproval
}

func (e *Executor) resolveGoToIf(node coreworkflow.NodeSpec, state *ExecutionState, indexByID map[string]int) (int, error) {
	if node.GoToIf == nil {
		return -1, nil
	}
	ok, err := coreworkflow.EvalBool(node.GoToIf.When, state.evalContext(state.index, state.total, state.item))
	if err != nil {
		return -1, err
	}
	if !ok {
		return -1, nil
	}
	target, ok := indexByID[node.GoToIf.Target]
	if !ok {
		return -1, fmt.Errorf("unknown go_to_if target %q", node.GoToIf.Target)
	}
	return target, nil
}

func (e *Executor) executeNode(ctx context.Context, state *ExecutionState, node coreworkflow.NodeSpec) corerun.NodeResult {
	if node.Kind == coreworkflow.NodeKindMap {
		return e.executeMap(ctx, state, node)
	}
	if node.ForEach != "" {
		return e.executeExpanded(ctx, state, node)
	}
	return e.executeSingle(ctx, state, node, "", nil, nil, nil)
}
