package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/thejerf/suture/v4"

	yamlrepo "github.com/diasYuri/agentflow/internal/adapters/yaml"
	"github.com/diasYuri/agentflow/internal/app"
	"github.com/diasYuri/agentflow/internal/core/ports"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
	runworkflow "github.com/diasYuri/agentflow/internal/core/runtime"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

type serviceAdder interface {
	Add(suture.Service) suture.ServiceToken
}

type Manager struct {
	cfg           Config
	runSupervisor serviceAdder
	logger        *slog.Logger
	store         RunStore
	workflowRepo  ports.WorkflowRepository
	workflowDefs  *WorkflowDefinitionService
	breaker       *CircuitBreaker

	mu           sync.Mutex
	records      map[string]*runRecord
	queue        []string
	runningCount int
}

type runRecord struct {
	run     WorkflowRun
	service *WorkflowRunService
}

func NewManager(cfg Config, runSupervisor serviceAdder, logger *slog.Logger) *Manager {
	return NewManagerWithStore(cfg, runSupervisor, logger, nil)
}

func NewManagerWithStore(cfg Config, runSupervisor serviceAdder, logger *slog.Logger, store RunStore) *Manager {
	if logger == nil {
		logger = slog.Default()
	}
	if cfg.MaxConcurrentRuns <= 0 {
		cfg.MaxConcurrentRuns = defaultMaxConcurrentRuns
	}
	workflowRepo := ports.WorkflowRepository(yamlrepo.NewWorkflowRepository())
	var workflowDefs *WorkflowDefinitionService
	if sqliteStore, ok := store.(*SQLiteRunStore); ok {
		workflowDefs = NewWorkflowDefinitionService(sqliteStore, defaultWorkflowDefinitionRoot())
		workflowRepo = newCompositeWorkflowRepository(workflowDefs.repository(), workflowRepo)
	}
	manager := &Manager{
		cfg:           cfg,
		runSupervisor: runSupervisor,
		logger:        logger,
		store:         store,
		workflowRepo:  workflowRepo,
		workflowDefs:  workflowDefs,
		records:       map[string]*runRecord{},
		queue:         []string{},
	}
	manager.loadPersistedRuns(context.Background())
	manager.promoteQueue()
	return manager
}

func (m *Manager) Serve(ctx context.Context) error {
	<-ctx.Done()
	m.cancelAll()
	return suture.ErrDoNotRestart
}

// SetCircuitBreaker wires the per-provider circuit breaker. Safe
// to call before Serve; nil disables the breaker.
func (m *Manager) SetCircuitBreaker(b *CircuitBreaker) {
	m.breaker = b
}

// CircuitBreaker returns the currently wired breaker (or nil).
func (m *Manager) CircuitBreaker() *CircuitBreaker {
	return m.breaker
}

// providersUsedByWorkflow inspects the workflow spec referenced by
// the request and returns the set of agent provider names that
// the workflow actually uses. An empty slice is returned when
// the workflow cannot be loaded (caller will still allow the run
// to enqueue; the per-node circuit will pause the run later).
func (m *Manager) providersUsedByWorkflow(ctx context.Context, ref string) []string {
	if m.workflowRepo == nil || ref == "" {
		return nil
	}
	spec, _, err := m.workflowRepo.Load(ctx, ref)
	if err != nil || spec == nil {
		return nil
	}
	seen := map[string]struct{}{}
	for _, node := range spec.Nodes {
		if node.Provider == "" {
			continue
		}
		seen[node.Provider] = struct{}{}
	}
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	return out
}

// unhealthyProviders returns the subset of names whose circuit is
// currently open. nil-safe; returns nil if no breaker is wired or
// no providers are reported as open.
func (m *Manager) unhealthyProviders(names []string) []string {
	if m.breaker == nil || len(names) == 0 {
		return nil
	}
	var out []string
	for _, n := range names {
		if m.breaker.IsOpen(n) {
			out = append(out, n)
		}
	}
	return out
}
func (m *Manager) StartWorkflow(req RunWorkflowRequest) (WorkflowRun, error) {
	if req.WorkflowRef == "" {
		return WorkflowRun{}, fmt.Errorf("workflow ref is required")
	}
	now := time.Now()
	runRoot := firstNonEmpty(req.RunRoot, req.OutputDir, m.cfg.RunRoot)
	effectiveReq := req
	if effectiveReq.RunRoot == "" {
		effectiveReq.RunRoot = runRoot
	}
	storedReq := effectiveReq
	m.mu.Lock()
	runID := m.newRunIDLocked(req.WorkflowRef, now)
	run := WorkflowRun{
		ID:        runID,
		Workflow:  req.WorkflowRef,
		RunDir:    filepath.Join(runRoot, runID),
		Status:    corerun.RunQueued,
		StartedAt: now,
		Tag:       req.Tag,
		Priority:  req.Priority,
		QueuedAt:  now,
		Request:   &storedReq,
	}
	// Circuit-breaker gate: if any provider used by the
	// workflow has an open circuit and the caller did not opt
	// out via AllowUnhealthyProvider, auto-pause the run with
	// reason "unhealthy_provider" before enqueueing.
	providers := m.providersUsedByWorkflow(context.Background(), req.WorkflowRef)
	unhealthy := m.unhealthyProviders(providers)
	if !req.AllowUnhealthyProvider && len(unhealthy) > 0 {
		run.Status = corerun.RunPaused
		run.PausedAt = now
		run.PauseReason = string(corerun.PauseReasonUnhealthyProvider)
		run.Error = "provider_unhealthy: circuit open for " + strings.Join(unhealthy, ",")
		run.TerminalError = run.Error
		run.FailureReason = run.Error
		run.QueuedAt = time.Time{}
		run.ResumeQueued = false
		m.records[runID] = &runRecord{run: run}
		m.persistLocked(run)
		m.mu.Unlock()
		return run, nil
	}
	m.records[runID] = &runRecord{run: run}
	m.enqueueLocked(runID)
	m.mu.Unlock()
	m.persist(run)
	m.promoteQueue()
	return run, nil
}

func (m *Manager) newRunIDLocked(workflowRef string, now time.Time) string {
	for attempt := 0; ; attempt++ {
		runID := runworkflow.NewRunID(workflowRef, now.Add(time.Duration(attempt)*time.Nanosecond))
		if _, exists := m.records[runID]; !exists {
			return runID
		}
	}
}

// enqueueLocked adds runID to the queue. Caller must hold m.mu.
func (m *Manager) enqueueLocked(runID string) {
	m.queue = append(m.queue, runID)
	m.sortQueueLocked()
}

// sortQueueLocked sorts the queue by priority desc, then by queued_at asc.
// Caller must hold m.mu.
func (m *Manager) sortQueueLocked() {
	sort.SliceStable(m.queue, func(i, j int) bool {
		recI := m.records[m.queue[i]]
		recJ := m.records[m.queue[j]]
		if recI == nil || recJ == nil {
			return i < j
		}
		if recI.run.Priority != recJ.run.Priority {
			return recI.run.Priority > recJ.run.Priority
		}
		if !recI.run.QueuedAt.Equal(recJ.run.QueuedAt) {
			return recI.run.QueuedAt.Before(recJ.run.QueuedAt)
		}
		return recI.run.StartedAt.Before(recJ.run.StartedAt)
	})
}

// removeFromQueueLocked removes runID from the queue. Caller must hold m.mu.
func (m *Manager) removeFromQueueLocked(runID string) {
	for i, id := range m.queue {
		if id == runID {
			m.queue = append(m.queue[:i], m.queue[i+1:]...)
			break
		}
	}
}

// promoteQueue promotes queued runs to running while there is capacity.
func (m *Manager) promoteQueue() {
	m.mu.Lock()
	defer m.mu.Unlock()
	maxConcurrency := m.cfg.MaxConcurrentRuns
	if maxConcurrency < 0 {
		maxConcurrency = 1
	}
	for len(m.queue) > 0 && m.runningCount < maxConcurrency {
		runID := m.queue[0]
		m.queue = m.queue[1:]
		record, ok := m.records[runID]
		if !ok {
			continue
		}
		if record.run.Status != corerun.RunQueued {
			continue
		}
		m.startRunLocked(runID)
	}
}

// startRunLocked transitions a run from queued to running and starts its service.
// Caller must hold m.mu.
func (m *Manager) startRunLocked(runID string) {
	record, ok := m.records[runID]
	if !ok || record.run.Status != corerun.RunQueued {
		return
	}
	if record.run.Request == nil {
		m.logger.Warn("skipping queued workflow without persisted request", "run_id", runID)
		return
	}
	req := *record.run.Request
	runRoot := firstNonEmpty(req.RunRoot, req.OutputDir, m.cfg.RunRoot)
	uc, err := app.NewRunWorkflowUseCase(app.RuntimeOptions{
		CodexPath:        firstNonEmpty(req.CodexPath, m.cfg.CodexPath, os.Getenv("AGENTFLOW_CODEX_PATH")),
		ClaudePath:       firstNonEmpty(req.ClaudePath, m.cfg.ClaudePath, os.Getenv("AGENTFLOW_CLAUDE_PATH")),
		PiPath:           firstNonEmpty(req.PiPath, m.cfg.PiPath, os.Getenv("AGENTFLOW_PI_PATH")),
		OpencodePath:     firstNonEmpty(req.OpencodePath, m.cfg.OpencodePath, os.Getenv("AGENTFLOW_OPENCODE_PATH")),
		FakeProviderPath: firstNonEmpty(req.FakeProviderPath, m.cfg.FakeProviderPath, os.Getenv("AGENTFLOW_FAKE_PROVIDER_PATH")),
		LogFormat:        req.LogFormat,
		EventsJSONL:      req.EventsJSONL,
		RunRoot:          runRoot,
		Workflows:        m.workflowRepo,
	})
	if err != nil {
		m.logger.Error("failed to create use case for run", "run_id", runID, "error", err)
		record.run.Status = corerun.RunFailed
		record.run.FinishedAt = time.Now()
		record.run.Error = err.Error()
		record.run.TerminalError = err.Error()
		record.run.QueuedAt = time.Time{}
		record.run.ResumeQueued = false
		m.persistLocked(record.run)
		return
	}
	resume := record.run.ResumeQueued
	service := NewWorkflowRunService(m, uc, req, runID, resume)
	record.service = service
	record.run.Status = corerun.RunRunning
	record.run.QueuedAt = time.Time{}
	record.run.ResumeQueued = false
	if resume {
		record.run.ResumeCount++
		record.run.PausedAt = time.Time{}
		record.run.PauseReason = ""
		record.run.ApprovalAt = time.Time{}
		record.run.ApprovalNodeID = ""
		record.run.ApprovalMessage = ""
		record.run.Error = ""
		record.run.TerminalError = ""
		record.run.FailureReason = ""
		record.run.FinishedAt = time.Time{}
	}
	m.runningCount++
	m.persistLocked(record.run)
	m.mu.Unlock()
	if m.runSupervisor != nil {
		m.runSupervisor.Add(service)
	}
	m.mu.Lock()
}

func (m *Manager) ListWorkflowDefinitions(ctx context.Context) ([]WorkflowDefinitionSummary, error) {
	if m.workflowDefs == nil {
		return nil, fmt.Errorf("workflow definitions are not configured")
	}
	return m.workflowDefs.List(ctx)
}

func (m *Manager) GetWorkflowDefinition(ctx context.Context, id string) (WorkflowDefinition, error) {
	if m.workflowDefs == nil {
		return WorkflowDefinition{}, fmt.Errorf("workflow definitions are not configured")
	}
	return m.workflowDefs.Get(ctx, id)
}

func (m *Manager) CreateWorkflowDefinition(ctx context.Context, spec coreworkflow.WorkflowSpec) (WorkflowDefinition, error) {
	if m.workflowDefs == nil {
		return WorkflowDefinition{}, fmt.Errorf("workflow definitions are not configured")
	}
	return m.workflowDefs.Create(ctx, spec)
}

func (m *Manager) UpdateWorkflowDefinition(ctx context.Context, id string, spec coreworkflow.WorkflowSpec) (WorkflowDefinition, error) {
	if m.workflowDefs == nil {
		return WorkflowDefinition{}, fmt.Errorf("workflow definitions are not configured")
	}
	return m.workflowDefs.Update(ctx, id, spec)
}

func (m *Manager) DeleteWorkflowDefinition(ctx context.Context, id string) error {
	if m.workflowDefs == nil {
		return fmt.Errorf("workflow definitions are not configured")
	}
	return m.workflowDefs.Delete(ctx, id)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func (m *Manager) ListWorkflows() []WorkflowRun {
	m.mu.Lock()
	defer m.mu.Unlock()
	runs := make([]WorkflowRun, 0, len(m.records))
	for _, record := range m.records {
		record.run = m.refreshRun(record.run, record.service != nil)
		runs = append(runs, record.run)
	}
	sort.Slice(runs, func(i, j int) bool {
		return runs[i].StartedAt.After(runs[j].StartedAt)
	})
	return runs
}

func (m *Manager) WorkflowStatus(runID string) (WorkflowRun, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	record, ok := m.records[runID]
	if !ok {
		return WorkflowRun{}, false
	}
	record.run = m.refreshRun(record.run, record.service != nil)
	return record.run, true
}

func (m *Manager) workflowRunSnapshot(runID string) (WorkflowRun, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	record, ok := m.records[runID]
	if !ok {
		return WorkflowRun{}, false
	}
	return record.run, true
}

func (m *Manager) CancelWorkflow(runID string) (WorkflowRun, error) {
	m.mu.Lock()
	record, ok := m.records[runID]
	if ok && record.run.Status == corerun.RunQueued {
		m.removeFromQueueLocked(runID)
		record.run.Status = corerun.RunCancelled
		record.run.FinishedAt = time.Now()
		record.run.ResumeQueued = false
		record.run.FailureReason = ""
		m.persistLocked(record.run)
		m.mu.Unlock()
		return record.run, nil
	}
	m.mu.Unlock()
	if !ok {
		return WorkflowRun{}, os.ErrNotExist
	}
	if record.service != nil {
		record.service.Cancel()
	}
	m.mark(runID, func(run *WorkflowRun) {
		switch run.Status {
		case corerun.RunCreated, corerun.RunRunning:
			run.Status = corerun.RunCancelled
			run.FinishedAt = time.Now()
			if record.service == nil {
				run.Error = "workflow is not active in this daemon process"
			}
			run.FailureReason = ""
		case corerun.RunPaused:
			run.Status = corerun.RunCancelled
			run.FinishedAt = time.Now()
			run.PausedAt = time.Time{}
			run.PauseReason = ""
			run.FailureReason = ""
		case corerun.RunWaitingApproval:
			run.Status = corerun.RunCancelled
			run.FinishedAt = time.Now()
			run.ApprovalAt = time.Time{}
			run.ApprovalNodeID = ""
			run.ApprovalMessage = ""
			run.FailureReason = ""
		}
	})
	if run, ok := m.WorkflowStatus(runID); ok && run.RunDir != "" {
		if data, err := os.ReadFile(filepath.Join(run.RunDir, "summary.json")); err == nil {
			var summary corerun.Summary
			if json.Unmarshal(data, &summary) == nil {
				summary.Status = corerun.RunCancelled
				summary.FinishedAt = time.Now()
				summary.DurationMS = summary.FinishedAt.Sub(summary.StartedAt).Milliseconds()
				_ = writeJSONFile(filepath.Join(run.RunDir, "summary.json"), summary)
			}
		}
	}
	m.clearCheckpointForRun(runID)
	run, _ := m.WorkflowStatus(runID)
	return run, nil
}

func (m *Manager) PauseWorkflow(runID string) (WorkflowRun, error) {
	m.mu.Lock()
	record, ok := m.records[runID]
	m.mu.Unlock()
	if !ok {
		return WorkflowRun{}, os.ErrNotExist
	}
	current := record.run
	switch current.Status {
	case corerun.RunPaused:
		got, _ := m.WorkflowStatus(runID)
		return got, nil
	case corerun.RunSuccess, corerun.RunFailed, corerun.RunCancelled:
		return WorkflowRun{}, fmt.Errorf("workflow run %q is already %s", runID, current.Status)
	}
	if record.service == nil {
		return WorkflowRun{}, fmt.Errorf("workflow run %q is not active in this daemon process", runID)
	}
	record.service.RequestPause()
	m.mark(runID, func(run *WorkflowRun) {
		if run.PauseReason == "" {
			run.PauseReason = string(corerun.PauseReasonManual)
		}
	})
	run, _ := m.WorkflowStatus(runID)
	return run, nil
}

func (m *Manager) ResumeWorkflow(runID string) (WorkflowRun, error) {
	m.mu.Lock()
	record, ok := m.records[runID]
	if !ok {
		m.mu.Unlock()
		return WorkflowRun{}, os.ErrNotExist
	}
	current := record.run
	if current.Status != corerun.RunPaused {
		m.mu.Unlock()
		return WorkflowRun{}, fmt.Errorf("workflow run %q is %s; only paused runs can be resumed", runID, current.Status)
	}
	if current.Request == nil {
		m.mu.Unlock()
		return WorkflowRun{}, fmt.Errorf("workflow run %q has no persisted request; cannot resume", runID)
	}
	record.run.Status = corerun.RunQueued
	record.run.ResumeQueued = true
	record.run.QueuedAt = time.Now()
	record.run.PausedAt = time.Time{}
	record.run.PauseReason = ""
	record.run.Error = ""
	record.run.TerminalError = ""
	record.run.FailureReason = ""
	record.run.FinishedAt = time.Time{}
	updated := record.run
	m.enqueueLocked(runID)
	m.persistLocked(updated)
	m.mu.Unlock()
	m.promoteQueue()
	if current, ok := m.WorkflowStatus(runID); ok {
		return current, nil
	}
	return updated, nil
}

func (m *Manager) ApproveWorkflow(runID string) (WorkflowRun, error) {
	m.mu.Lock()
	record, ok := m.records[runID]
	m.mu.Unlock()
	if !ok {
		return WorkflowRun{}, os.ErrNotExist
	}
	current := record.run
	if current.Status != corerun.RunWaitingApproval {
		return WorkflowRun{}, fmt.Errorf("workflow run %q is %s; only wait_approval runs can be approved", runID, current.Status)
	}
	if current.Request == nil {
		return WorkflowRun{}, fmt.Errorf("workflow run %q has no persisted request; cannot approve", runID)
	}
	if current.RunDir == "" {
		return WorkflowRun{}, fmt.Errorf("workflow run %q has no run directory", runID)
	}
	checkpointPath := filepath.Join(current.RunDir, "checkpoint.json")
	data, err := os.ReadFile(checkpointPath)
	if err != nil {
		return WorkflowRun{}, err
	}
	var checkpoint corerun.Checkpoint
	if err := json.Unmarshal(data, &checkpoint); err != nil {
		return WorkflowRun{}, err
	}
	if checkpoint.Approval == nil || checkpoint.Approval.NodeID == "" {
		return WorkflowRun{}, fmt.Errorf("workflow run %q checkpoint is missing approval state", runID)
	}
	approval := *checkpoint.Approval
	if checkpoint.Nodes == nil {
		checkpoint.Nodes = map[string]corerun.NodeResult{}
	}
	if _, exists := checkpoint.Nodes[approval.NodeID]; !exists {
		checkpoint.Nodes[approval.NodeID] = corerun.NodeResult{
			RunID:    runID,
			NodeID:   approval.NodeID,
			Status:   corerun.NodeSuccess,
			Output:   map[string]any{"decision": "approved", "message": approval.Message},
			Stdout:   "",
			Stderr:   "",
			Duration: 0,
			Attempts: 1,
		}
	}
	checkpoint.Status = corerun.RunRunning
	checkpoint.Approval = nil
	checkpoint.UpdatedAt = time.Now()
	if err := writeJSONFile(checkpointPath, checkpoint); err != nil {
		return WorkflowRun{}, err
	}
	m.mu.Lock()
	record.run.Status = corerun.RunQueued
	record.run.ResumeQueued = true
	record.run.QueuedAt = time.Now()
	record.run.ApprovalAt = time.Time{}
	record.run.ApprovalNodeID = ""
	record.run.ApprovalMessage = ""
	record.run.Error = ""
	record.run.TerminalError = ""
	record.run.FailureReason = ""
	record.run.FinishedAt = time.Time{}
	updated := record.run
	m.enqueueLocked(runID)
	m.persistLocked(updated)
	m.mu.Unlock()
	m.promoteQueue()
	if current, ok := m.WorkflowStatus(runID); ok {
		return current, nil
	}
	return updated, nil
}

func (m *Manager) RejectWorkflow(runID, reason string) (WorkflowRun, error) {
	m.mu.Lock()
	record, ok := m.records[runID]
	m.mu.Unlock()
	if !ok {
		return WorkflowRun{}, os.ErrNotExist
	}
	current := record.run
	if current.Status != corerun.RunWaitingApproval {
		return WorkflowRun{}, fmt.Errorf("workflow run %q is %s; only wait_approval runs can be rejected", runID, current.Status)
	}
	if reason == "" {
		if current.ApprovalMessage != "" {
			reason = "approval rejected: " + current.ApprovalMessage
		} else {
			reason = "approval rejected"
		}
	}
	m.mark(runID, func(run *WorkflowRun) {
		run.Status = corerun.RunFailed
		run.FinishedAt = time.Now()
		run.Error = reason
		run.TerminalError = reason
		run.FailureReason = reason
	})
	if current.RunDir != "" {
		if data, err := os.ReadFile(filepath.Join(current.RunDir, "summary.json")); err == nil {
			var summary corerun.Summary
			if json.Unmarshal(data, &summary) == nil {
				summary.Status = corerun.RunFailed
				summary.FinishedAt = time.Now()
				summary.DurationMS = summary.FinishedAt.Sub(summary.StartedAt).Milliseconds()
				_ = writeJSONFile(filepath.Join(current.RunDir, "summary.json"), summary)
			}
		}
	}
	m.clearCheckpointForRun(runID)
	run, _ := m.WorkflowStatus(runID)
	return run, nil
}

// RetryNode marks a node for retry and resumes the run from the checkpoint.
// The run must be paused or failed. The node result is cleared so the runtime re-executes it.
func (m *Manager) RetryNode(runID, nodeID string) (WorkflowRun, error) {
	m.mu.Lock()
	record, ok := m.records[runID]
	m.mu.Unlock()
	if !ok {
		return WorkflowRun{}, os.ErrNotExist
	}
	current := record.run
	if current.Status != corerun.RunPaused && current.Status != corerun.RunFailed {
		return WorkflowRun{}, fmt.Errorf("workflow run %q is %s; only paused or failed runs can retry a node", runID, current.Status)
	}
	if current.RunDir == "" {
		return WorkflowRun{}, fmt.Errorf("workflow run %q has no run directory", runID)
	}
	checkpointPath := filepath.Join(current.RunDir, "checkpoint.json")
	data, err := os.ReadFile(checkpointPath)
	if err != nil {
		return WorkflowRun{}, err
	}
	var checkpoint corerun.Checkpoint
	if err := json.Unmarshal(data, &checkpoint); err != nil {
		return WorkflowRun{}, err
	}
	delete(checkpoint.Nodes, nodeID)
	checkpoint.RetryNodeID = nodeID
	checkpoint.Status = corerun.RunRunning
	checkpoint.Reason = ""
	checkpoint.UpdatedAt = time.Now()
	if err := writeJSONFile(checkpointPath, checkpoint); err != nil {
		return WorkflowRun{}, err
	}
	return m.startResumedService(runID, current.Request)
}

// RerunPartial restarts a terminal run from a specific node, clearing results from that node onward.
func (m *Manager) RerunPartial(runID, fromNodeID string) (WorkflowRun, error) {
	m.mu.Lock()
	record, ok := m.records[runID]
	m.mu.Unlock()
	if !ok {
		return WorkflowRun{}, os.ErrNotExist
	}
	current := record.run
	if !isTerminalRunStatus(current.Status) {
		return WorkflowRun{}, fmt.Errorf("workflow run %q is %s; only terminal runs can be partially rerun", runID, current.Status)
	}
	if current.RunDir == "" {
		return WorkflowRun{}, fmt.Errorf("workflow run %q has no run directory", runID)
	}
	checkpointPath := filepath.Join(current.RunDir, "checkpoint.json")
	data, err := os.ReadFile(checkpointPath)
	if err != nil {
		return WorkflowRun{}, err
	}
	var checkpoint corerun.Checkpoint
	if err := json.Unmarshal(data, &checkpoint); err != nil {
		return WorkflowRun{}, err
	}
	// Clear results for the target node and all subsequent nodes.
	planPath := filepath.Join(current.RunDir, "plan.json")
	planData, err := os.ReadFile(planPath)
	if err != nil {
		return WorkflowRun{}, err
	}
	var plan struct {
		Order []string `json:"order"`
	}
	if err := json.Unmarshal(planData, &plan); err != nil {
		return WorkflowRun{}, err
	}
	found := false
	for i, id := range plan.Order {
		if id == fromNodeID {
			checkpoint.Cursor = i
			found = true
		}
		if found {
			delete(checkpoint.Nodes, id)
		}
	}
	if !found {
		return WorkflowRun{}, fmt.Errorf("node %q not found in plan", fromNodeID)
	}
	checkpoint.Status = corerun.RunRunning
	checkpoint.Reason = ""
	checkpoint.UpdatedAt = time.Now()
	if err := writeJSONFile(checkpointPath, checkpoint); err != nil {
		return WorkflowRun{}, err
	}
	// Reset summary so the run appears active again.
	if data, err := os.ReadFile(filepath.Join(current.RunDir, "summary.json")); err == nil {
		var summary corerun.Summary
		if json.Unmarshal(data, &summary) == nil {
			summary.Status = corerun.RunRunning
			summary.FinishedAt = time.Time{}
			_ = writeJSONFile(filepath.Join(current.RunDir, "summary.json"), summary)
		}
	}
	return m.startResumedService(runID, current.Request)
}

// startResumedService creates a new service for a resumed/retry/rerun run.
func (m *Manager) startResumedService(runID string, req *RunWorkflowRequest) (WorkflowRun, error) {
	if req == nil {
		return WorkflowRun{}, fmt.Errorf("workflow run %q has no persisted request", runID)
	}
	runRoot := firstNonEmpty(req.RunRoot, req.OutputDir, m.cfg.RunRoot)
	uc, err := app.NewRunWorkflowUseCase(app.RuntimeOptions{
		CodexPath:        firstNonEmpty(req.CodexPath, m.cfg.CodexPath, os.Getenv("AGENTFLOW_CODEX_PATH")),
		ClaudePath:       firstNonEmpty(req.ClaudePath, m.cfg.ClaudePath, os.Getenv("AGENTFLOW_CLAUDE_PATH")),
		PiPath:           firstNonEmpty(req.PiPath, m.cfg.PiPath, os.Getenv("AGENTFLOW_PI_PATH")),
		OpencodePath:     firstNonEmpty(req.OpencodePath, m.cfg.OpencodePath, os.Getenv("AGENTFLOW_OPENCODE_PATH")),
		FakeProviderPath: firstNonEmpty(req.FakeProviderPath, m.cfg.FakeProviderPath, os.Getenv("AGENTFLOW_FAKE_PROVIDER_PATH")),
		LogFormat:        req.LogFormat,
		EventsJSONL:      req.EventsJSONL,
		RunRoot:          runRoot,
		Workflows:        m.workflowRepo,
	})
	if err != nil {
		return WorkflowRun{}, err
	}
	// Circuit-breaker gate for resumed runs: providers may have
	// tripped between pause and resume.
	providers := m.providersUsedByWorkflow(context.Background(), req.WorkflowRef)
	unhealthy := m.unhealthyProviders(providers)
	if !req.AllowUnhealthyProvider && len(unhealthy) > 0 {
		m.mu.Lock()
		record, ok := m.records[runID]
		if !ok {
			m.mu.Unlock()
			return WorkflowRun{}, os.ErrNotExist
		}
		record.run.Status = corerun.RunPaused
		record.run.PausedAt = time.Now()
		record.run.PauseReason = string(corerun.PauseReasonUnhealthyProvider)
		record.run.Error = "provider_unhealthy: circuit open for " + strings.Join(unhealthy, ",")
		record.run.TerminalError = record.run.Error
		record.run.FailureReason = record.run.Error
		record.run.ResumeQueued = false
		updated := record.run
		m.persistLocked(updated)
		m.mu.Unlock()
		return updated, nil
	}
	service := NewWorkflowRunService(m, uc, *req, runID, true)
	m.mu.Lock()
	record, ok := m.records[runID]
	if !ok {
		m.mu.Unlock()
		return WorkflowRun{}, os.ErrNotExist
	}
	record.service = service
	record.run.Status = corerun.RunRunning
	record.run.ResumeQueued = false
	record.run.ResumeCount++
	record.run.PausedAt = time.Time{}
	record.run.PauseReason = ""
	record.run.ApprovalAt = time.Time{}
	record.run.ApprovalNodeID = ""
	record.run.ApprovalMessage = ""
	record.run.Error = ""
	record.run.TerminalError = ""
	record.run.FailureReason = ""
	record.run.FinishedAt = time.Time{}
	updated := record.run
	m.runningCount++
	m.persistLocked(updated)
	m.mu.Unlock()
	m.runSupervisor.Add(service)
	return updated, nil
}

func (m *Manager) clearCheckpointForRun(runID string) {
	m.mu.Lock()
	record, ok := m.records[runID]
	m.mu.Unlock()
	if !ok {
		return
	}
	if record.run.RunDir == "" {
		return
	}
	_ = os.Remove(filepath.Join(record.run.RunDir, "checkpoint.json"))
}

func (m *Manager) WorkflowLogs(runID string) ([]string, error) {
	logMemStats(m.logger, "WorkflowLogs start", slog.String("run_id", runID))
	defer func() {
		logMemStats(m.logger, "WorkflowLogs end", slog.String("run_id", runID))
	}()
	run, ok := m.WorkflowStatus(runID)
	if !ok {
		return nil, os.ErrNotExist
	}
	file, err := os.Open(filepath.Join(run.RunDir, "events.jsonl"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []string{}, nil
		}
		return nil, err
	}
	defer file.Close()
	var lines []string
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	return lines, scanner.Err()
}

func (m *Manager) WorkflowEvents(runID string, cursor int, limit int) (WorkflowEventsResponse, error) {
	logMemStats(m.logger, "WorkflowEvents start", slog.String("run_id", runID), slog.Int("cursor", cursor), slog.Int("limit", limit))
	defer func() {
		logMemStats(m.logger, "WorkflowEvents end", slog.String("run_id", runID))
	}()
	if limit <= 0 {
		limit = defaultEventLimit
	}
	if limit > maxEventLimit {
		limit = maxEventLimit
	}
	if cursor < 0 {
		cursor = 0
	}

	run, ok := m.workflowRunSnapshot(runID)
	if !ok {
		return WorkflowEventsResponse{}, os.ErrNotExist
	}

	response := WorkflowEventsResponse{
		RunID:      runID,
		NextCursor: cursor,
		Events:     make([]WorkflowEventDTO, 0, limit),
	}

	eventsPath := filepath.Join(run.RunDir, "events.jsonl")
	file, err := os.Open(eventsPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return response, nil
		}
		return WorkflowEventsResponse{}, err
	}
	defer file.Close()

	var masker *corerun.SecretMasker
	if run.Request != nil && len(run.Request.Vars) > 0 {
		m := corerun.NewSecretMasker(run.Request.Vars)
		masker = &m
	}

	scanner := bufio.NewScanner(file)
	const maxCapacity = 1024 * 1024
	buf := make([]byte, maxCapacity)
	scanner.Buffer(buf, maxCapacity)

	lineIndex := 0
	collected := 0

	for scanner.Scan() {
		if lineIndex < cursor {
			lineIndex++
			continue
		}

		if collected >= limit {
			response.HasMore = true
			response.NextCursor = lineIndex
			break
		}

		line := scanner.Bytes()
		var event corerun.Event
		if err := json.Unmarshal(line, &event); err != nil {
			lineIndex++
			response.NextCursor = lineIndex
			continue
		}

		if masker != nil {
			event = masker.MaskEvent(event)
		}

		dto := WorkflowEventDTO{
			Cursor:     lineIndex,
			Timestamp:  event.Timestamp,
			RunID:      event.RunID,
			Type:       event.Type,
			NodeID:     event.NodeID,
			InstanceID: event.InstanceID,
			Path:       event.Path,
			Attempt:    event.Attempt,
			Data:       event.Data,
		}
		response.Events = append(response.Events, dto)
		collected++
		lineIndex++
		response.NextCursor = lineIndex
	}

	if err := scanner.Err(); err != nil {
		return WorkflowEventsResponse{}, err
	}

	return response, nil
}

func (m *Manager) refreshRun(run WorkflowRun, active bool) WorkflowRun {
	logMemStats(m.logger, "refreshRun start", slog.String("run_id", run.ID))
	progress, err := loadProgress(run.RunDir)
	logMemStats(m.logger, "refreshRun end", slog.String("run_id", run.ID), slog.Int("total_steps", progress.TotalSteps), slog.Int("completed_steps", len(progress.CompletedSteps)), slog.Int("pending_steps", len(progress.PendingSteps)), slog.Int("recent_events", len(progress.RecentEvents)))
	if err != nil {
		return run
	}
	run.CurrentStep = progress.CurrentStep
	run.CompletedSteps = progress.CompletedSteps
	run.PendingSteps = progress.PendingSteps
	run.TotalSteps = progress.TotalSteps
	if run.TerminalError == "" {
		run.TerminalError = progress.TerminalError
	}
	if run.Error == "" {
		run.Error = progress.TerminalError
	}
	if len(progress.RecentEvents) > 0 {
		run.RecentEvents = progress.RecentEvents
	}
	if progress.Paused && !active && run.Status != corerun.RunQueued && run.Status != corerun.RunCancelled && run.Status != corerun.RunSuccess && run.Status != corerun.RunFailed {
		run.Status = corerun.RunPaused
		if run.PauseReason == "" && progress.PauseReason != "" {
			run.PauseReason = progress.PauseReason
		}
	}
	if run.Status == corerun.RunPaused && run.PauseReason == "" && progress.PauseReason != "" {
		run.PauseReason = progress.PauseReason
	}
	if progress.ApprovalPending && run.Status != corerun.RunQueued && run.Status != corerun.RunCancelled && run.Status != corerun.RunSuccess && run.Status != corerun.RunFailed {
		run.Status = corerun.RunWaitingApproval
	}
	if run.ApprovalNodeID == "" && progress.ApprovalNodeID != "" {
		run.ApprovalNodeID = progress.ApprovalNodeID
	}
	if run.ApprovalMessage == "" && progress.ApprovalMessage != "" {
		run.ApprovalMessage = progress.ApprovalMessage
	}
	if run.FailureReason == "" && (run.Status == corerun.RunFailed || run.Status == corerun.RunPaused) {
		if run.Error != "" {
			run.FailureReason = run.Error
		} else if run.TerminalError != "" {
			run.FailureReason = run.TerminalError
		}
	}
	return run
}

func (m *Manager) markRunning(runID string) {
	m.mark(runID, func(run *WorkflowRun) {
		if isTerminalRunStatus(run.Status) {
			return
		}
		run.Status = corerun.RunRunning
		run.CurrentStep = ""
		run.TerminalError = ""
	})
}

func (m *Manager) finish(runID string, result runworkflow.RunResult, err error) {
	m.mark(runID, func(run *WorkflowRun) {
		wasCancelled := run.Status == corerun.RunCancelled
		if result.RunDir != "" {
			run.RunDir = result.RunDir
		}
		if wasCancelled {
			applyProgress(run, result.Summary)
			run.Status = corerun.RunCancelled
			if run.FinishedAt.IsZero() {
				run.FinishedAt = time.Now()
			}
			run.ResumeQueued = false
			run.PausedAt = time.Time{}
			run.PauseReason = ""
			run.FailureReason = ""
			if err != nil && run.Error == "" {
				run.Error = err.Error()
				run.TerminalError = err.Error()
			}
			return
		}
		if result.Status != "" {
			run.Status = result.Status
		}
		applyProgress(run, result.Summary)
		if result.Status == corerun.RunPaused {
			run.ResumeQueued = false
			run.PausedAt = time.Now()
			if run.PauseReason == "" {
				if result.PauseReason != "" {
					run.PauseReason = string(result.PauseReason)
				} else {
					run.PauseReason = string(corerun.PauseReasonPauseWhenFail)
				}
			}
			run.FailureReason = result.FailureReason
			run.FinishedAt = time.Time{}
			run.Error = ""
			run.TerminalError = ""
			return
		}
		if result.Status == corerun.RunWaitingApproval {
			run.ResumeQueued = false
			run.ApprovalAt = time.Now()
			run.ApprovalNodeID = result.ApprovalNodeID
			run.ApprovalMessage = result.ApprovalMessage
			run.PausedAt = time.Time{}
			run.PauseReason = ""
			run.FinishedAt = time.Time{}
			run.FailureReason = ""
			run.Error = ""
			run.TerminalError = ""
			return
		}
		run.FinishedAt = time.Now()
		run.ResumeQueued = false
		run.PausedAt = time.Time{}
		run.PauseReason = ""
		run.FailureReason = result.FailureReason
		if err != nil {
			run.Error = err.Error()
			run.TerminalError = err.Error()
			if run.Status == "" || run.Status == corerun.RunRunning {
				run.Status = corerun.RunFailed
			}
		} else {
			run.Error = ""
			run.TerminalError = ""
		}
	})
	m.releaseRunSlot(runID)
	if err != nil {
		if !errors.Is(err, context.Canceled) && result.Status != corerun.RunCancelled {
			m.logger.Error("workflow finished with error", "run_id", runID, "error", err)
			return
		}
		m.logger.Info("workflow cancelled", "run_id", runID, "error", err)
	}
	if result.Status == corerun.RunPaused {
		m.logger.Info("workflow paused", "run_id", runID)
		return
	}
	if result.Status == corerun.RunWaitingApproval {
		m.logger.Info("workflow waiting approval", "run_id", runID)
		return
	}
	m.logger.Info("workflow finished", "run_id", runID, "status", result.Status)
}

func (m *Manager) releaseRunSlot(runID string) {
	m.mu.Lock()
	if record, ok := m.records[runID]; ok {
		record.service = nil
	}
	if m.runningCount > 0 {
		m.runningCount--
	}
	m.mu.Unlock()
	m.promoteQueue()
}

func isTerminalRunStatus(status corerun.RunStatus) bool {
	return status == corerun.RunSuccess || status == corerun.RunFailed || status == corerun.RunCancelled
}

func (m *Manager) mark(runID string, update func(*WorkflowRun)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if record, ok := m.records[runID]; ok {
		update(&record.run)
		m.persistLocked(record.run)
	}
}

func (m *Manager) cancelAll() {
	m.mu.Lock()
	records := make([]*runRecord, 0, len(m.records))
	for _, record := range m.records {
		records = append(records, record)
	}
	m.mu.Unlock()
	for _, record := range records {
		if record.service != nil {
			record.service.Cancel()
		}
	}
}

func (m *Manager) loadPersistedRuns(ctx context.Context) {
	if m.store == nil {
		return
	}
	runs, err := m.store.LoadRuns(ctx)
	if err != nil {
		m.logger.Error("load persisted workflow runs", "error", err)
		return
	}
	for _, run := range runs {
		switch run.Status {
		case corerun.RunRunning:
			run.Status = corerun.RunFailed
			run.FinishedAt = time.Now()
			run.Error = "daemon restarted while workflow was running"
			run.TerminalError = run.Error
			run.FailureReason = "daemon_restarted"
			m.persist(run)
			m.records[run.ID] = &runRecord{run: run}
		case corerun.RunQueued:
			// Re-enqueue runs that were waiting when the daemon stopped.
			m.records[run.ID] = &runRecord{run: run}
			m.enqueueLocked(run.ID)
		case corerun.RunPaused, corerun.RunWaitingApproval:
			// Preserve pause/approval state across restarts.
			m.records[run.ID] = &runRecord{run: run}
		default:
			// Terminal states and created are loaded as-is.
			m.records[run.ID] = &runRecord{run: run}
		}
	}
}

func (m *Manager) persist(run WorkflowRun) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.persistLocked(run)
}

func (m *Manager) persistLocked(run WorkflowRun) {
	if m.store == nil {
		return
	}
	if err := m.store.UpsertRun(context.Background(), run); err != nil {
		m.logger.Error("persist workflow run", "run_id", run.ID, "error", err)
	}
}

func writeJSONFile(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

type WorkflowRunService struct {
	manager *Manager
	uc      *runworkflow.RunWorkflowUseCase
	req     RunWorkflowRequest
	runID   string
	resume  bool
	pause   *runworkflow.PauseController

	mu              sync.Mutex
	cancel          context.CancelFunc
	cancelRequested bool
}

func NewWorkflowRunService(manager *Manager, uc *runworkflow.RunWorkflowUseCase, req RunWorkflowRequest, runID string, resume bool) *WorkflowRunService {
	return &WorkflowRunService{
		manager: manager,
		uc:      uc,
		req:     req,
		runID:   runID,
		resume:  resume,
		pause:   runworkflow.NewPauseController(),
	}
}

func (s *WorkflowRunService) Serve(ctx context.Context) error {
	runCtx, cancel := context.WithCancel(ctx)
	s.mu.Lock()
	s.cancel = cancel
	if s.cancelRequested {
		cancel()
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.cancel = nil
		s.mu.Unlock()
		cancel()
	}()

	s.manager.markRunning(s.runID)
	opts := runOptions(s.req, s.runID)
	if s.resume {
		opts = resumeOptions(s.req, s.runID)
	}
	opts.Pause = s.pause
	if s.manager.breaker != nil {
		opts.OnProviderDeath = s.manager.breaker.RecordDeath
		opts.OnProviderSuccess = s.manager.breaker.RecordSuccess
	}
	result, err := s.uc.Run(runCtx, opts)
	s.manager.finish(s.runID, result, err)
	return suture.ErrDoNotRestart
}

func (s *WorkflowRunService) Cancel() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cancelRequested = true
	if s.cancel != nil {
		s.cancel()
	}
}

func (s *WorkflowRunService) RequestPause() {
	if s == nil || s.pause == nil {
		return
	}
	s.pause.Request()
}

func applyProgress(run *WorkflowRun, summary corerun.Summary) {
	run.TotalSteps = len(summary.Nodes)
	run.CompletedSteps = run.CompletedSteps[:0]
	run.PendingSteps = run.PendingSteps[:0]
	run.CurrentStep = ""
	for _, id := range sortedNodeIDs(summary.Nodes) {
		node := summary.Nodes[id]
		switch node.Status {
		case corerun.NodeSuccess, corerun.NodeSkipped, corerun.NodeFailed, corerun.NodeCancelled, corerun.NodeTimeout:
			run.CompletedSteps = append(run.CompletedSteps, id)
		default:
			run.PendingSteps = append(run.PendingSteps, id)
			if run.CurrentStep == "" {
				run.CurrentStep = id
			}
		}
	}
	if run.CurrentStep == "" && len(run.PendingSteps) > 0 {
		run.CurrentStep = run.PendingSteps[0]
	}
}

type runProgress struct {
	CurrentStep     string
	CompletedSteps  []string
	PendingSteps    []string
	TotalSteps      int
	TerminalError   string
	RecentEvents    []string
	Paused          bool
	PauseReason     string
	ApprovalPending bool
	ApprovalNodeID  string
	ApprovalMessage string
}

func loadProgress(runDir string) (runProgress, error) {
	progress := runProgress{}
	if runDir == "" {
		return progress, os.ErrNotExist
	}
	planPath := filepath.Join(runDir, "plan.json")
	data, err := os.ReadFile(planPath)
	if err != nil {
		return progress, err
	}
	var plan struct {
		Order []string `json:"order"`
	}
	if err := json.Unmarshal(data, &plan); err != nil {
		return progress, err
	}
	progress.TotalSteps = len(plan.Order)
	progress.PendingSteps = append(progress.PendingSteps, plan.Order...)
	completed := map[string]struct{}{}
	checkpointPath := filepath.Join(runDir, "checkpoint.json")
	if data, err := os.ReadFile(checkpointPath); err == nil {
		var checkpoint corerun.Checkpoint
		if err := json.Unmarshal(data, &checkpoint); err == nil {
			for id, result := range checkpoint.Nodes {
				if result.Status == corerun.NodeSuccess || result.Status == corerun.NodeSkipped || result.Status == corerun.NodeFailed || result.Status == corerun.NodeCancelled || result.Status == corerun.NodeTimeout {
					completed[id] = struct{}{}
				}
			}
			if checkpoint.Status == corerun.RunWaitingApproval {
				progress.ApprovalPending = true
			}
			if checkpoint.Approval != nil {
				progress.ApprovalNodeID = checkpoint.Approval.NodeID
				progress.ApprovalMessage = checkpoint.Approval.Message
				if progress.ApprovalNodeID != "" && progress.CurrentStep == "" {
					progress.CurrentStep = progress.ApprovalNodeID
				}
			}
		}
	}
	eventsPath := filepath.Join(runDir, "events.jsonl")
	if lines, err := tailLines(eventsPath, 20); err == nil {
		progress.RecentEvents = lines
	}
	if events, err := loadRunEvents(eventsPath); err == nil {
		for _, event := range events {
			switch event.Type {
			case "node.started", "node.instance.started", "node.ready", "node.expanded":
				if event.NodeID != "" && progress.CurrentStep == "" {
					progress.CurrentStep = event.NodeID
				}
			case "node.skipped", "node.completed", "node.failed", "node.instance.completed", "node.instance.failed":
				if event.NodeID != "" {
					completed[event.NodeID] = struct{}{}
				}
			case "run.pausing":
				if event.Data != nil {
					if reason, _ := event.Data["reason"].(string); reason != "" {
						progress.PauseReason = reason
					}
				}
				if event.NodeID != "" {
					progress.CurrentStep = event.NodeID
				}
			case "run.paused":
				progress.Paused = true
				if event.Data != nil {
					if reason, _ := event.Data["reason"].(string); reason != "" {
						progress.PauseReason = reason
					}
				}
			case "run.wait_approval":
				progress.ApprovalPending = true
				if event.NodeID != "" {
					progress.ApprovalNodeID = event.NodeID
					if progress.CurrentStep == "" {
						progress.CurrentStep = event.NodeID
					}
				}
				if event.Data != nil {
					if message, _ := event.Data["message"].(string); message != "" {
						progress.ApprovalMessage = message
					}
					if nodeID, _ := event.Data["node_id"].(string); nodeID != "" {
						progress.ApprovalNodeID = nodeID
					}
				}
			case "run.resumed":
				progress.Paused = false
				progress.PauseReason = ""
				progress.ApprovalPending = false
				progress.ApprovalNodeID = ""
				progress.ApprovalMessage = ""
			case "run.failed":
				if event.Data != nil {
					if status, _ := event.Data["status"].(string); status != "" {
						progress.TerminalError = status
					}
				}
			}
		}
	}
	progress.CompletedSteps = progress.CompletedSteps[:0]
	progress.PendingSteps = progress.PendingSteps[:0]
	for _, id := range plan.Order {
		if _, ok := completed[id]; ok {
			progress.CompletedSteps = append(progress.CompletedSteps, id)
			continue
		}
		progress.PendingSteps = append(progress.PendingSteps, id)
		if progress.CurrentStep == "" {
			progress.CurrentStep = id
		}
	}
	if progress.ApprovalPending && progress.ApprovalNodeID != "" {
		progress.CurrentStep = progress.ApprovalNodeID
	}
	return progress, nil
}

type jsonlEvent struct {
	Type   string         `json:"type"`
	NodeID string         `json:"node_id"`
	Data   map[string]any `json:"data"`
}

func loadRunEvents(path string) ([]jsonlEvent, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var events []jsonlEvent
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		var event jsonlEvent
		if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
			continue
		}
		events = append(events, event)
	}
	return events, scanner.Err()
}

func tailLines(path string, limit int) ([]string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var lines []string
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
		if len(lines) > limit {
			lines = lines[1:]
		}
	}
	return lines, scanner.Err()
}

func sortedNodeIDs(nodes map[string]corerun.NodeResult) []string {
	ids := make([]string, 0, len(nodes))
	for id := range nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func safeJoin(base, rel string) (string, error) {
	if err := validateArtifactRelativePath(rel); err != nil {
		return "", err
	}
	if err := validateArtifactAncestors(base, rel); err != nil {
		return "", err
	}
	return filepath.Join(base, filepath.FromSlash(rel)), nil
}

func isSymlink(path string) bool {
	fi, err := os.Lstat(path)
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeSymlink != 0
}

func detectFileContentType(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	var sample [512]byte
	n, err := file.Read(sample[:])
	if err != nil && n == 0 {
		return ""
	}
	return http.DetectContentType(sample[:n])
}

func (m *Manager) maskerForRun(run WorkflowRun) *corerun.SecretMasker {
	if run.Request != nil && len(run.Request.Vars) > 0 {
		masker := corerun.NewSecretMasker(run.Request.Vars)
		return &masker
	}
	return nil
}

func (m *Manager) loadArtifactIndex(runDir string) (map[string]corerun.Artifact, error) {
	indexPath := filepath.Join(runDir, "artifacts", "index.json")
	data, err := os.ReadFile(indexPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var index map[string]corerun.Artifact
	if err := json.Unmarshal(data, &index); err != nil {
		return nil, err
	}
	if index == nil {
		return map[string]corerun.Artifact{}, nil
	}
	return index, nil
}

func artifactToDTO(a corerun.Artifact) WorkflowArtifactDTO {
	return WorkflowArtifactDTO{
		ID:           a.ID,
		Name:         a.Name,
		Path:         a.ID,
		Size:         a.SizeBytes,
		ContentType:  a.MediaType,
		RunID:        a.RunID,
		NodeID:       a.NodeID,
		InstanceID:   a.InstanceID,
		RelativePath: a.RelativePath,
		MediaType:    a.MediaType,
		SizeBytes:    a.SizeBytes,
		CreatedAt:    a.CreatedAt,
		Kind:         a.Kind,
		Description:  a.Description,
	}
}

func (m *Manager) fallbackScanArtifacts(runDir string) ([]WorkflowArtifactDTO, error) {
	var artifacts []WorkflowArtifactDTO
	artifactsDir := filepath.Join(runDir, "artifacts")
	if err := filepath.WalkDir(artifactsDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		if isSymlink(path) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(artifactsDir, path)
		if err != nil {
			return err
		}
		artifacts = append(artifacts, WorkflowArtifactDTO{
			ID:          rel,
			Name:        filepath.Base(rel),
			Path:        rel,
			Size:        info.Size(),
			ContentType: detectFileContentType(path),
			ModifiedAt:  info.ModTime(),
		})
		return nil
	}); err != nil {
		return nil, err
	}
	return artifacts, nil
}

func (m *Manager) WorkflowArtifacts(runID string) (WorkflowArtifactsResponse, error) {
	run, ok := m.WorkflowStatus(runID)
	if !ok {
		return WorkflowArtifactsResponse{}, os.ErrNotExist
	}
	resp := WorkflowArtifactsResponse{
		RunID:     runID,
		Artifacts: []WorkflowArtifactDTO{},
	}
	index, err := m.loadArtifactIndex(run.RunDir)
	if err != nil {
		return WorkflowArtifactsResponse{}, err
	}
	if len(index) > 0 {
		for _, a := range index {
			resp.Artifacts = append(resp.Artifacts, artifactToDTO(a))
		}
		sort.Slice(resp.Artifacts, func(i, j int) bool {
			return resp.Artifacts[i].ID < resp.Artifacts[j].ID
		})
		return resp, nil
	}
	// Fallback to filesystem scan for old runs without index.
	artifacts, err := m.fallbackScanArtifacts(run.RunDir)
	if err != nil {
		return WorkflowArtifactsResponse{}, err
	}
	resp.Artifacts = artifacts
	return resp, nil
}

func isTextMediaType(mt string) bool {
	return strings.HasPrefix(mt, "text/") ||
		mt == "application/json" ||
		mt == "application/x-yaml" ||
		mt == "application/javascript" ||
		mt == "application/xml" ||
		mt == "application/sql"
}

func (m *Manager) WorkflowArtifact(runID, artifactID string) (WorkflowArtifactResponse, error) {
	logMemStats(m.logger, "WorkflowArtifact start", slog.String("run_id", runID), slog.String("artifact_id", artifactID))
	defer func() {
		logMemStats(m.logger, "WorkflowArtifact end", slog.String("run_id", runID), slog.String("artifact_id", artifactID))
	}()
	run, ok := m.WorkflowStatus(runID)
	if !ok {
		return WorkflowArtifactResponse{}, os.ErrNotExist
	}
	index, err := m.loadArtifactIndex(run.RunDir)
	if err != nil {
		return WorkflowArtifactResponse{}, err
	}
	var artifact corerun.Artifact
	if len(index) > 0 {
		var found bool
		artifact, found = index[artifactID]
		if !found {
			return WorkflowArtifactResponse{}, os.ErrNotExist
		}
	}
	artifactsDir := filepath.Join(run.RunDir, "artifacts")
	var path string
	if artifact.ID != "" {
		path, err = safeJoin(artifactsDir, artifact.RelativePath)
		if err != nil {
			return WorkflowArtifactResponse{}, err
		}
	} else {
		path, err = safeJoin(artifactsDir, artifactID)
		if err != nil {
			return WorkflowArtifactResponse{}, fmt.Errorf("invalid artifact id: %w", err)
		}
	}
	if isSymlink(path) {
		return WorkflowArtifactResponse{}, fmt.Errorf("symlink not allowed")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return WorkflowArtifactResponse{}, os.ErrNotExist
		}
		return WorkflowArtifactResponse{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return WorkflowArtifactResponse{}, err
	}
	masker := m.maskerForRun(run)
	if masker != nil {
		data = []byte(masker.MaskString(string(data)))
	}
	mt := artifact.MediaType
	if mt == "" {
		mt = http.DetectContentType(data)
	}
	text := isTextMediaType(mt)
	resp := WorkflowArtifactResponse{
		ID:           artifactID,
		Name:         filepath.Base(artifactID),
		Path:         artifactID,
		Size:         info.Size(),
		ContentType:  mt,
		RunID:        runID,
		NodeID:       artifact.NodeID,
		InstanceID:   artifact.InstanceID,
		RelativePath: artifact.RelativePath,
		MediaType:    mt,
		SizeBytes:    info.Size(),
		CreatedAt:    artifact.CreatedAt,
		Kind:         artifact.Kind,
		Description:  artifact.Description,
		IsText:       text,
	}
	if text {
		resp.Encoding = "text"
		if len(data) > MaxArtifactInline {
			resp.Truncated = true
			resp.TextContent = string(data[:MaxArtifactInline])
		} else {
			resp.TextContent = string(data)
		}
	} else {
		resp.Encoding = "base64"
		resp.Truncated = true
	}
	return resp, nil
}

func validateArtifactRelativePath(rel string) error {
	if rel == "" {
		return fmt.Errorf("path is empty")
	}
	clean := filepath.Clean(rel)
	if filepath.IsAbs(clean) {
		return fmt.Errorf("path is absolute")
	}
	if strings.Contains(clean, "..") {
		return fmt.Errorf("path contains ..")
	}
	if strings.HasPrefix(filepath.ToSlash(clean), "..") {
		return fmt.Errorf("path escapes base directory")
	}
	return nil
}

func validateArtifactAncestors(baseDir, rel string) error {
	current := baseDir
	parts := strings.Split(filepath.ToSlash(filepath.Clean(rel)), "/")
	for i, part := range parts {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("artifact path is a symlink")
		}
		if i < len(parts)-1 && !info.IsDir() {
			return fmt.Errorf("path is not a directory")
		}
	}
	return nil
}

func (m *Manager) WorkflowArtifactPath(runID, artifactID string) (string, error) {
	run, ok := m.WorkflowStatus(runID)
	if !ok {
		return "", os.ErrNotExist
	}
	index, err := m.loadArtifactIndex(run.RunDir)
	if err != nil {
		return "", err
	}
	if len(index) == 0 {
		return "", fmt.Errorf("artifact index not available for run %s", runID)
	}
	artifact, found := index[artifactID]
	if !found {
		return "", os.ErrNotExist
	}
	artifactsDir := filepath.Join(run.RunDir, "artifacts")
	path, err := safeJoin(artifactsDir, artifact.RelativePath)
	if err != nil {
		return "", err
	}
	if isSymlink(path) {
		return "", fmt.Errorf("symlink not allowed")
	}
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", os.ErrNotExist
		}
		return "", err
	}
	return path, nil
}

func nodeResultToDTO(result corerun.NodeResult) WorkflowNodeResultDTO {
	dto := WorkflowNodeResultDTO{
		NodeID:     result.NodeID,
		InstanceID: result.InstanceID,
		Path:       result.Path,
		Index:      result.Index,
		Status:     string(result.Status),
		Output:     result.Output,
		Outputs:    result.Outputs,
		Stdout:     result.Stdout,
		Stderr:     result.Stderr,
		Error:      result.Error,
		ExitCode:   result.ExitCode,
		Attempts:   result.Attempts,
	}
	if result.Duration > 0 {
		dto.Duration = result.Duration.Milliseconds()
	}
	return dto
}

func (m *Manager) WorkflowNodes(runID string) (WorkflowNodesResponse, error) {
	logMemStats(m.logger, "WorkflowNodes start", slog.String("run_id", runID))
	defer func(start time.Time) {
		logMemStats(m.logger, "WorkflowNodes end", slog.String("run_id", runID), slog.Duration("elapsed", time.Since(start)))
	}(time.Now())
	run, ok := m.WorkflowStatus(runID)
	if !ok {
		return WorkflowNodesResponse{}, os.ErrNotExist
	}
	resp := WorkflowNodesResponse{
		RunID: runID,
		Nodes: []WorkflowNodeResultDTO{},
	}
	nodesDir := filepath.Join(run.RunDir, "nodes")
	masker := m.maskerForRun(run)
	if err := filepath.WalkDir(nodesDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() || d.Name() != "result.json" {
			return nil
		}
		if isSymlink(path) {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var result corerun.NodeResult
		if err := json.Unmarshal(data, &result); err != nil {
			return nil
		}
		if masker != nil {
			result = masker.MaskNodeResult(result)
		}
		resp.Nodes = append(resp.Nodes, nodeResultToDTO(result))
		return nil
	}); err != nil {
		return WorkflowNodesResponse{}, err
	}
	sort.Slice(resp.Nodes, func(i, j int) bool {
		if resp.Nodes[i].NodeID != resp.Nodes[j].NodeID {
			return resp.Nodes[i].NodeID < resp.Nodes[j].NodeID
		}
		if resp.Nodes[i].InstanceID != resp.Nodes[j].InstanceID {
			return resp.Nodes[i].InstanceID < resp.Nodes[j].InstanceID
		}
		ii, ji := -1, -1
		if resp.Nodes[i].Index != nil {
			ii = *resp.Nodes[i].Index
		}
		if resp.Nodes[j].Index != nil {
			ji = *resp.Nodes[j].Index
		}
		return ii < ji
	})
	return resp, nil
}

func (m *Manager) WorkflowNode(runID, nodeID string) (WorkflowNodeResponse, error) {
	run, ok := m.WorkflowStatus(runID)
	if !ok {
		return WorkflowNodeResponse{}, os.ErrNotExist
	}
	resp := WorkflowNodeResponse{
		RunID:  runID,
		NodeID: nodeID,
	}
	nodesDir := filepath.Join(run.RunDir, "nodes")
	masker := m.maskerForRun(run)
	found := false
	if err := filepath.WalkDir(nodesDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() || d.Name() != "result.json" {
			return nil
		}
		if isSymlink(path) {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var result corerun.NodeResult
		if err := json.Unmarshal(data, &result); err != nil {
			return nil
		}
		if result.NodeID != nodeID {
			return nil
		}
		found = true
		if masker != nil {
			result = masker.MaskNodeResult(result)
		}
		resp.Instances = append(resp.Instances, nodeResultToDTO(result))
		return nil
	}); err != nil {
		return WorkflowNodeResponse{}, err
	}
	if !found {
		return WorkflowNodeResponse{}, os.ErrNotExist
	}
	sort.Slice(resp.Instances, func(i, j int) bool {
		if resp.Instances[i].InstanceID != resp.Instances[j].InstanceID {
			return resp.Instances[i].InstanceID < resp.Instances[j].InstanceID
		}
		ii, ji := -1, -1
		if resp.Instances[i].Index != nil {
			ii = *resp.Instances[i].Index
		}
		if resp.Instances[j].Index != nil {
			ji = *resp.Instances[j].Index
		}
		return ii < ji
	})
	return resp, nil
}

func (m *Manager) WorkflowSummary(runID string) (WorkflowSummaryResponse, error) {
	run, ok := m.WorkflowStatus(runID)
	if !ok {
		return WorkflowSummaryResponse{}, os.ErrNotExist
	}
	summary, err := m.loadRunSummary(run)
	if err != nil {
		return WorkflowSummaryResponse{}, err
	}
	return WorkflowSummaryResponse{RunID: runID, Summary: summary}, nil
}

func (m *Manager) loadRunSummary(run WorkflowRun) (corerun.Summary, error) {
	var summary corerun.Summary
	if run.RunDir == "" {
		return summary, os.ErrNotExist
	}
	data, err := os.ReadFile(filepath.Join(run.RunDir, "summary.json"))
	if err != nil {
		return summary, err
	}
	if err := json.Unmarshal(data, &summary); err != nil {
		return summary, err
	}
	masker := m.maskerForRun(run)
	if masker != nil {
		summary = masker.MaskSummary(summary)
	}
	if len(summary.Timeline) == 0 || len(summary.AgentUsage) == 0 {
		timeline, usage, err := m.loadRunDiagnostics(run.RunDir)
		if err == nil {
			if len(summary.Timeline) == 0 {
				summary.Timeline = timeline
			}
			if len(summary.AgentUsage) == 0 {
				summary.AgentUsage = usage
			}
		}
	}
	return summary, nil
}

func (m *Manager) WorkflowTimeline(runID string, cursor, limit int) (WorkflowTimelineResponse, error) {
	run, ok := m.WorkflowStatus(runID)
	if !ok {
		return WorkflowTimelineResponse{}, os.ErrNotExist
	}
	if limit <= 0 {
		limit = defaultEventLimit
	}
	if limit > maxEventLimit {
		limit = maxEventLimit
	}
	if cursor < 0 {
		cursor = 0
	}

	summary, err := m.loadRunSummary(run)
	if err == nil && len(summary.Timeline) > 0 {
		entries := summary.Timeline
		total := len(entries)
		if cursor > total {
			cursor = total
		}
		end := cursor + limit
		hasMore := false
		if end > total {
			end = total
		} else {
			hasMore = true
		}
		return WorkflowTimelineResponse{
			RunID:      runID,
			Entries:    append([]corerun.TimelineEntry(nil), entries[cursor:end]...),
			NextCursor: end,
			HasMore:    hasMore,
		}, nil
	}

	entries, err := m.loadRunTimeline(run.RunDir)
	if err != nil {
		return WorkflowTimelineResponse{}, err
	}
	if cursor > len(entries) {
		cursor = len(entries)
	}
	end := cursor + limit
	hasMore := false
	if end > len(entries) {
		end = len(entries)
	} else {
		hasMore = true
	}
	return WorkflowTimelineResponse{
		RunID:      runID,
		Entries:    append([]corerun.TimelineEntry(nil), entries[cursor:end]...),
		NextCursor: end,
		HasMore:    hasMore,
	}, nil
}

func (m *Manager) WorkflowInspect(runID string) (WorkflowInspectResponse, error) {
	run, ok := m.WorkflowStatus(runID)
	if !ok {
		return WorkflowInspectResponse{}, os.ErrNotExist
	}
	resp := WorkflowInspectResponse{
		RunID:           runID,
		Workflow:        run.Workflow,
		Status:          run.Status,
		StartedAt:       run.StartedAt,
		FinishedAt:      run.FinishedAt,
		ApprovalAt:      run.ApprovalAt,
		CurrentStep:     run.CurrentStep,
		CompletedSteps:  append([]string(nil), run.CompletedSteps...),
		PendingSteps:    append([]string(nil), run.PendingSteps...),
		TotalSteps:      run.TotalSteps,
		Error:           run.Error,
		TerminalError:   run.TerminalError,
		FailureReason:   run.FailureReason,
		ApprovalNodeID:  run.ApprovalNodeID,
		ApprovalMessage: run.ApprovalMessage,
		Tag:             run.Tag,
	}

	summary, err := m.loadRunSummary(run)
	if err == nil {
		if resp.Workflow == "" {
			resp.Workflow = summary.Workflow
		}
		resp.DurationMS = summary.DurationMS
		resp.FailedNodes = summary.FailedNodes
		resp.Retries = summary.Retries
		resp.AgentCalls = summary.AgentCalls
		resp.BashCalls = summary.BashCalls
		resp.FirstError = summary.FirstError
		resp.SlowestNodes = append([]corerun.SlowestNode(nil), summary.SlowestNodes...)
		resp.AgentUsage = append([]corerun.AgentUsage(nil), summary.AgentUsage...)
		resp.ArtifactCount = summary.ArtifactCount
	}

	nodeCount, _ := m.countNodeResults(run.RunDir)
	resp.NodeCount = nodeCount

	if resp.ArtifactCount == 0 {
		artifactCount, _ := m.countArtifacts(run.RunDir)
		resp.ArtifactCount = artifactCount
	}

	return resp, nil
}

func (m *Manager) loadRunTimeline(runDir string) ([]corerun.TimelineEntry, error) {
	eventsPath := filepath.Join(runDir, "events.jsonl")
	file, err := os.Open(eventsPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	const maxCapacity = 1024 * 1024
	buf := make([]byte, maxCapacity)
	scanner.Buffer(buf, maxCapacity)

	entries := make([]corerun.TimelineEntry, 0, defaultEventLimit)
	for scanner.Scan() {
		var event corerun.Event
		if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
			continue
		}
		entries = append(entries, corerun.TimelineEntry{
			Timestamp:  event.Timestamp,
			Type:       event.Type,
			NodeID:     event.NodeID,
			InstanceID: event.InstanceID,
			Attempt:    event.Attempt,
		})
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return entries, nil
}

func (m *Manager) loadRunAgentUsage(runDir string) ([]corerun.AgentUsage, error) {
	eventsPath := filepath.Join(runDir, "events.jsonl")
	file, err := os.Open(eventsPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	const maxCapacity = 1024 * 1024
	buf := make([]byte, maxCapacity)
	scanner.Buffer(buf, maxCapacity)

	usage := make([]corerun.AgentUsage, 0)
	for scanner.Scan() {
		var event corerun.Event
		if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
			continue
		}
		if event.Type != "agent.usage" {
			continue
		}
		entry := corerun.AgentUsage{}
		if provider, ok := event.Data["provider"].(string); ok {
			entry.Provider = provider
		}
		if model, ok := event.Data["model"].(string); ok {
			entry.Model = model
		}
		if inputTokens, ok := numericValue(event.Data["input_tokens"]); ok {
			entry.InputTokens = inputTokens
		}
		if outputTokens, ok := numericValue(event.Data["output_tokens"]); ok {
			entry.OutputTokens = outputTokens
		}
		if totalTokens, ok := numericValue(event.Data["total_tokens"]); ok {
			entry.TotalTokens = totalTokens
		}
		if costUSD, ok := floatValue(event.Data["cost_usd"]); ok {
			entry.CostUSD = costUSD
		}
		usage = append(usage, entry)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return usage, nil
}

func (m *Manager) loadRunDiagnostics(runDir string) ([]corerun.TimelineEntry, []corerun.AgentUsage, error) {
	timeline, err := m.loadRunTimeline(runDir)
	if err != nil {
		return nil, nil, err
	}
	usage, err := m.loadRunAgentUsage(runDir)
	if err != nil {
		return nil, nil, err
	}
	return timeline, usage, nil
}

func numericValue(value any) (int64, bool) {
	switch v := value.(type) {
	case float64:
		return int64(v), true
	case float32:
		return int64(v), true
	case int:
		return int64(v), true
	case int64:
		return v, true
	case json.Number:
		n, err := v.Int64()
		if err == nil {
			return n, true
		}
	}
	return 0, false
}

func floatValue(value any) (float64, bool) {
	switch v := value.(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case json.Number:
		n, err := v.Float64()
		if err == nil {
			return n, true
		}
	}
	return 0, false
}

func (m *Manager) countNodeResults(runDir string) (int, error) {
	nodesDir := filepath.Join(runDir, "nodes")
	count := 0
	err := filepath.WalkDir(nodesDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if !d.IsDir() && d.Name() == "result.json" {
			count++
		}
		return nil
	})
	return count, err
}

func (m *Manager) countArtifacts(runDir string) (int, error) {
	index, err := m.loadArtifactIndex(runDir)
	if err == nil && len(index) > 0 {
		return len(index), nil
	}
	artifactsDir := filepath.Join(runDir, "artifacts")
	count := 0
	err = filepath.WalkDir(artifactsDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if !d.IsDir() {
			count++
		}
		return nil
	})
	return count, err
}

func (m *Manager) WorkflowPlan(runID string) (WorkflowPlanResponse, error) {
	run, ok := m.WorkflowStatus(runID)
	if !ok {
		return WorkflowPlanResponse{}, os.ErrNotExist
	}
	resp := WorkflowPlanResponse{RunID: runID}
	masker := m.maskerForRun(run)

	if data, err := os.ReadFile(filepath.Join(run.RunDir, "run.json")); err == nil {
		var meta map[string]any
		if err := json.Unmarshal(data, &meta); err == nil {
			resp.Metadata = meta
		}
	}
	if data, err := os.ReadFile(filepath.Join(run.RunDir, "workflow.yaml")); err == nil {
		workflow := string(data)
		if masker != nil {
			workflow = masker.MaskString(workflow)
		}
		resp.Workflow = workflow
	}
	if data, err := os.ReadFile(filepath.Join(run.RunDir, "normalized.json")); err == nil {
		var norm map[string]any
		if err := json.Unmarshal(data, &norm); err == nil {
			if masker != nil {
				norm = maskMap(*masker, norm)
			}
			resp.Normalized = norm
		}
	}
	if data, err := os.ReadFile(filepath.Join(run.RunDir, "plan.json")); err == nil {
		var plan map[string]any
		if err := json.Unmarshal(data, &plan); err == nil {
			if masker != nil {
				plan = maskMap(*masker, plan)
			}
			resp.Plan = plan
		}
	}
	return resp, nil
}

func maskMap(masker corerun.SecretMasker, value map[string]any) map[string]any {
	if value == nil {
		return nil
	}
	out := make(map[string]any, len(value))
	for key, item := range value {
		out[key] = masker.MaskValue(item)
	}
	return out
}
