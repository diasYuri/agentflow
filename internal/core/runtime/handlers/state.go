package handlers

import (
	"fmt"
	"sync"
	"time"

	"golang.org/x/sync/semaphore"

	"github.com/diasYuri/agentflow/internal/core/maestro"
	coreports "github.com/diasYuri/agentflow/internal/core/ports"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type ExecutionState struct {
	runID                 string
	workspace             coreworkspace.Context
	actor                 maestro.Actor
	workflowPath          string
	plan                  coreworkflow.ExecutionPlan
	inputs                map[string]any
	vars                  map[string]any
	secrets               map[string]any
	masker                corerun.SecretMasker
	nodes                 map[string]any
	results               map[string]corerun.NodeResult
	agentSessions         map[string]corerun.AgentSession
	agentSessionsMu       sync.RWMutex
	global                *semaphore.Weighted
	startedAt             time.Time
	failed                bool
	parent                *ExecutionState
	path                  []string
	baseWorkingDir        string
	item                  any
	index                 *int
	total                 *int
	metrics               *executionMetrics
	cursor                int
	pause                 PauseSignaller
	worktreeEnabled       bool
	worktreeProvider      string
	worktreeAgentProvider string
	worktreePath          string
	destinationWorkingDir string
	worktreeBaseCommit    string
	worktree              coreports.Worktree
	tag                   string
	pauseReason           corerun.PauseReason
	approvalNodeID        string
	approvalMessage       string
	pauseOnUnhealthyNode  string
	onProviderDeath       func(provider string)
	onProviderSuccess     func(provider string)
}

func newExecutionState(runID string, plan coreworkflow.ExecutionPlan, inputs map[string]any, secrets map[string]any, masker corerun.SecretMasker, startedAt time.Time) *ExecutionState {
	return &ExecutionState{
		runID: runID, plan: plan, inputs: inputs, vars: plan.Workflow.Vars, secrets: secrets, masker: masker,
		nodes: map[string]any{}, results: map[string]corerun.NodeResult{}, agentSessions: map[string]corerun.AgentSession{}, startedAt: startedAt,
		metrics: newExecutionMetrics(),
	}
}

func agentSessionKey(nodeID, instanceID string) string {
	if instanceID == "" {
		return nodeID
	}
	return nodeID + ":" + instanceID
}

func (s *ExecutionState) agentSession(nodeID, instanceID string) *corerun.AgentSession {
	root := s.root()
	root.agentSessionsMu.RLock()
	session, ok := root.agentSessions[agentSessionKey(nodeID, instanceID)]
	root.agentSessionsMu.RUnlock()
	if !ok {
		return nil
	}
	copy := session
	copy.Metadata = nil
	return &copy
}

func (s *ExecutionState) saveAgentSession(nodeID, instanceID string, session corerun.AgentSession) {
	if session.ID == "" && session.Token == "" {
		return
	}
	session.Metadata = nil
	root := s.root()
	root.agentSessionsMu.Lock()
	root.agentSessions[agentSessionKey(nodeID, instanceID)] = session
	root.agentSessionsMu.Unlock()
}

func (s *ExecutionState) requestPauseOnUnhealthy(nodeID string) {
	root := s.root()
	root.pauseOnUnhealthyNode = nodeID
}

func (s *ExecutionState) providerDeathCallback() func(string) {
	return s.root().onProviderDeath
}

func (s *ExecutionState) providerSuccessCallback() func(string) {
	return s.root().onProviderSuccess
}

func (s *ExecutionState) incrementAgentCalls(nodeID string) { s.metrics.incrementAgentCalls(nodeID) }

func (s *ExecutionState) incrementBashCalls(nodeID string) { s.metrics.incrementBashCalls(nodeID) }

func (s *ExecutionState) incrementRetries() { s.metrics.incrementRetries() }

func (s *ExecutionState) agentCalls() int { return s.metrics.agentCallsValue() }

func (s *ExecutionState) bashCalls() int { return s.metrics.bashCallsValue() }

func (s *ExecutionState) retries() int { return s.metrics.retriesValue() }

func (s *ExecutionState) recordNodeMetrics(result corerun.NodeResult) {
	s.metrics.recordNodeMetrics(result)
}

func (s *ExecutionState) recordFirstError(message string) { s.metrics.recordFirstError(message) }

func (s *ExecutionState) recordAgentUsage(provider, model string, usage *coreports.Usage, costUSD float64) {
	s.metrics.recordAgentUsage(provider, model, usage, costUSD)
}

func (s *ExecutionState) recordArtifact(count int) { s.metrics.recordArtifact(count) }

func (s *ExecutionState) addTimeline(entry corerun.TimelineEntry) { s.metrics.addTimeline(entry) }

func (s *ExecutionState) nodeMetricsMap() map[string]corerun.NodeMetrics {
	return s.metrics.nodeMetricsMap()
}

func (s *ExecutionState) agentUsage() []corerun.AgentUsage { return s.metrics.agentUsageValues() }

func (s *ExecutionState) timeline() []corerun.TimelineEntry { return s.metrics.timelineValues() }

func (s *ExecutionState) artifactCount() int { return s.metrics.artifactCountValue() }

func (s *ExecutionState) firstError() string { return s.metrics.firstErrorValue() }

func (s *ExecutionState) restoreMetrics(metrics corerun.CheckpointMetrics) {
	s.metrics.restore(metrics)
}

func (s *ExecutionState) set(id string, result corerun.NodeResult) {
	if len(result.Path) == 0 {
		result.Path = append([]string(nil), s.path...)
	}
	s.results[id] = result
	artifacts := make(map[string]any, len(result.Artifacts))
	for _, art := range result.Artifacts {
		key := exprSafeKey(art.Name)
		artifacts[key] = map[string]any{"id": art.ID, "name": art.Name, "media_type": art.MediaType}
	}
	s.nodes[id] = map[string]any{
		"status": string(result.Status), "output": result.Output, "outputs": result.Outputs, "declared_outputs": result.DeclaredOutputs,
		"stdout": result.Stdout, "stderr": result.Stderr, "exit_code": result.ExitCode, "error": result.Error, "path": result.Path,
		"artifacts": artifacts,
	}
}

func (s *ExecutionState) dependenciesReady(node coreworkflow.NodeSpec) error {
	for _, dep := range node.DependsOn {
		if !s.hasResult(dep) {
			return fmt.Errorf("dependency %q has not completed", dep)
		}
	}
	return nil
}

func (s *ExecutionState) evalContext(index *int, total *int, item any) coreworkflow.EvalContext {
	if index == nil {
		index = s.index
	}
	if total == nil {
		total = s.total
	}
	if item == nil {
		item = s.item
	}
	return coreworkflow.EvalContext{
		Inputs: s.inputs, Vars: s.vars, Secrets: s.secrets, Nodes: s.mergedNodes(), Item: item, Index: index, Total: total,
		Run: map[string]any{
			"id":           s.runID,
			"workflow":     s.plan.Workflow.Name,
			"workspace_id": s.workspace.WorkspaceID,
			"project_id":   s.workspace.ProjectID,
		},
	}
}

func (s *ExecutionState) failFast(node coreworkflow.NodeSpec) bool {
	if node.FailFast != nil {
		return *node.FailFast
	}
	if s.plan.Workflow.Execution.FailFast != nil {
		return *s.plan.Workflow.Execution.FailFast
	}
	return true
}

func (s *ExecutionState) hasResult(id string) bool {
	if _, ok := s.results[id]; ok {
		return true
	}
	if s.parent != nil {
		return s.parent.hasResult(id)
	}
	return false
}

func (s *ExecutionState) mergedNodes() map[string]any {
	out := map[string]any{}
	if s.parent != nil {
		for key, value := range s.parent.mergedNodes() {
			out[key] = value
		}
	}
	for key, value := range s.nodes {
		out[key] = value
	}
	return out
}

func (s *ExecutionState) spawn(plan coreworkflow.ExecutionPlan, path []string) *ExecutionState {
	return &ExecutionState{
		runID:                 s.runID,
		workspace:             s.workspace,
		workflowPath:          s.workflowPath,
		plan:                  plan,
		inputs:                s.inputs,
		vars:                  s.vars,
		secrets:               s.secrets,
		masker:                s.masker,
		nodes:                 map[string]any{},
		results:               map[string]corerun.NodeResult{},
		agentSessions:         s.root().agentSessions,
		global:                s.global,
		startedAt:             s.startedAt,
		parent:                s,
		path:                  append([]string(nil), path...),
		baseWorkingDir:        s.baseWorkingDir,
		metrics:               s.metrics,
		pause:                 s.pause,
		worktreeEnabled:       s.worktreeEnabled,
		worktreeProvider:      s.worktreeProvider,
		worktreeAgentProvider: s.worktreeAgentProvider,
		worktreePath:          s.worktreePath,
		destinationWorkingDir: s.destinationWorkingDir,
		worktreeBaseCommit:    s.worktreeBaseCommit,
		worktree:              s.worktree,
		tag:                   s.tag,
		pauseReason:           s.pauseReason,
		pauseOnUnhealthyNode:  s.pauseOnUnhealthyNode,
		approvalNodeID:        s.approvalNodeID,
		approvalMessage:       s.approvalMessage,
		onProviderDeath:       s.onProviderDeath,
		onProviderSuccess:     s.onProviderSuccess,
	}
}

func (s *ExecutionState) root() *ExecutionState {
	for s != nil && s.parent != nil {
		s = s.parent
	}
	return s
}
