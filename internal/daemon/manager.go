package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/thejerf/suture/v4"

	yamlrepo "github.com/diasYuri/agentflow/internal/adapters/yaml"
	executionapp "github.com/diasYuri/agentflow/internal/app/execution"
	"github.com/diasYuri/agentflow/internal/bootstrap"
	coreexecution "github.com/diasYuri/agentflow/internal/core/execution"
	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	"github.com/diasYuri/agentflow/internal/core/ports"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
	runworkflow "github.com/diasYuri/agentflow/internal/core/runtime"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type serviceAdder interface {
	Add(suture.Service) suture.ServiceToken
}

type Manager struct {
	cfg            Config
	runSupervisor  serviceAdder
	logger         *slog.Logger
	store          RunStore
	workflowRepo   ports.WorkflowRepository
	workflowDefs   *WorkflowDefinitionService
	breaker        *CircuitBreaker
	executions     *executionapp.Service
	knowledge      ports.AgentKnowledgeRetriever
	knowledgeActor coremaestro.Actor

	mu           sync.Mutex
	records      map[string]*runRecord
	queue        []string
	runningCount int

	// healSupervisor is the long-lived heal queue
	// runner. Wired in NewManagerWithStore. nil when
	// the heal feature is disabled.
	healSupervisor *HealSupervisor
}

type runRecord struct {
	run     WorkflowRun
	service *WorkflowRunService
}

func NewManager(cfg Config, runSupervisor serviceAdder, logger *slog.Logger) *Manager {
	return NewManagerWithStore(cfg, runSupervisor, logger, nil)
}

func NewManagerWithStore(cfg Config, runSupervisor serviceAdder, logger *slog.Logger, store RunStore) *Manager {
	return newManagerWithStore(cfg, runSupervisor, logger, store, nil)
}

func NewManagerWithStoreAndExecutionService(cfg Config, runSupervisor serviceAdder, logger *slog.Logger, store RunStore, executions *executionapp.Service) *Manager {
	return newManagerWithStore(cfg, runSupervisor, logger, store, executions)
}

func newManagerWithStore(cfg Config, runSupervisor serviceAdder, logger *slog.Logger, store RunStore, executions *executionapp.Service) *Manager {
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
		executions:    executions,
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

func (m *Manager) SetCircuitBreaker(b *CircuitBreaker) {
	m.breaker = b
}

func (m *Manager) SetExecutionService(service *executionapp.Service) {
	m.executions = service
}

func (m *Manager) SetKnowledge(retriever ports.AgentKnowledgeRetriever, actor coremaestro.Actor) {
	m.knowledge, m.knowledgeActor = retriever, actor
}

func (m *Manager) CircuitBreaker() *CircuitBreaker {
	return m.breaker
}

// SetHealSupervisor attaches a HealSupervisor to the
// manager. The supervisor is the long-lived owner of
// the heal queue; the manager holds a reference so the
// HTTP handler can dispatch through it. Called once at
// daemon boot, immediately after NewManagerWithStore.
func (m *Manager) SetHealSupervisor(s *HealSupervisor) {
	m.healSupervisor = s
	if s != nil {
		// Rebuild the in-memory queue from any
		// pending markers on disk. This handles
		// daemon restarts cleanly: any heal job
		// that was `pending` before the crash is
		// reloaded and dispatched when its run
		// finishes.
		_ = s.loadPersistedHealJobs(m.cfg.RunRoot)
	}
}

// RegisterHealJob is the public entry point used by
// the /v1/heal-jobs handler. Delegates to the
// supervisor when one is configured; returns an error
// when the heal feature is disabled.
func (m *Manager) RegisterHealJob(job HealJob) (HealJob, error) {
	if m.healSupervisor == nil {
		return HealJob{}, fmt.Errorf("heal feature is not configured on this daemon")
	}
	return m.healSupervisor.RegisterHealJob(job)
}

// ListHealJobs is the read-side handler for
// /v1/heal-jobs GET. Returns an empty slice when the
// heal feature is disabled.
func (m *Manager) ListHealJobs() []HealJob {
	if m.healSupervisor == nil {
		return nil
	}
	return m.healSupervisor.ListHealJobs()
}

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
	effectiveReq := req
	if strings.TrimSpace(effectiveReq.WorkspaceID) == "" {
		effectiveReq.WorkspaceID = string(coreworkspace.DefaultWorkspaceID)
	}
	scope := coreworkspace.Context{
		WorkspaceID: coreworkspace.WorkspaceID(effectiveReq.WorkspaceID),
		ProjectID:   coreworkspace.ProjectID(effectiveReq.ProjectID),
		ProjectName: effectiveReq.ProjectName,
	}.Normalize()
	if err := scope.Validate(); err != nil {
		return WorkflowRun{}, fmt.Errorf("invalid workspace context: %w", err)
	}
	if ref, err := m.resolveWorkflowRef(context.Background(), scope, effectiveReq.WorkflowRef); err != nil {
		return WorkflowRun{}, err
	} else {
		effectiveReq.WorkflowRef = ref
	}
	runRoot := firstNonEmpty(req.RunRoot, req.OutputDir)
	if runRoot == "" {
		runRoot = m.cfg.RunRoot
		if effectiveReq.WorkspaceID != string(coreworkspace.DefaultWorkspaceID) {
			runRoot = filepath.Join(filepath.Dir(m.cfg.RunRoot), "workspaces", effectiveReq.WorkspaceID, "runs")
		}
	}
	if effectiveReq.RunRoot == "" {
		effectiveReq.RunRoot = runRoot
	}
	source := req.Source.Normalize()
	effectiveReq.ExecutionID = ""
	storedReq := effectiveReq
	m.mu.Lock()
	runID := m.newRunIDLocked(req.WorkflowRef, now)
	// Source-based subdirectory routing. Goal runs live under
	// `<runRoot>/dynamic/<id>/` so they never collide with file-
	// loaded runs and can be backed up / cleaned up independently.
	runDir := filepath.Join(runRoot, runID)
	if sub := source.Subdir(); sub != "" {
		runDir = filepath.Join(runRoot, sub, runID)
	}
	run := WorkflowRun{
		ID:          runID,
		WorkspaceID: effectiveReq.WorkspaceID,
		ProjectID:   effectiveReq.ProjectID,
		ProjectName: effectiveReq.ProjectName,
		Workflow:    req.WorkflowRef,
		RunDir:      runDir,
		Status:      corerun.RunQueued,
		StartedAt:   now,
		Tag:         req.Tag,
		Priority:    req.Priority,
		QueuedAt:    now,
		Source:      source,
		Request:     &storedReq,
	}
	if err := m.createWorkflowExecution(&run); err != nil {
		m.mu.Unlock()
		return WorkflowRun{}, err
	}
	providers := m.providersUsedByWorkflow(context.Background(), effectiveReq.WorkflowRef)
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
		if m.executions != nil {
			if err := m.executions.Pause(context.Background(), coreworkspaceContext(run), workflowExecutionID(run)); err != nil {
				m.mu.Unlock()
				return WorkflowRun{}, err
			}
		}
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

func (m *Manager) resolveWorkflowRef(ctx context.Context, scope coreworkspace.Context, ref string) (string, error) {
	if m.workflowDefs == nil || isWorkflowPathRef(ref) {
		return ref, nil
	}
	_, path, err := m.workflowDefs.LoadInWorkspace(ctx, scope, ref)
	if err == nil {
		return path, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return ref, nil
	}
	return "", err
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
	for attempts := len(m.queue); attempts > 0 && len(m.queue) > 0 && m.runningCount < maxConcurrency; attempts-- {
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
	uc, err := bootstrap.NewRunWorkflowUseCase(bootstrap.RuntimeOptions{
		CodexPath:        firstNonEmpty(req.CodexPath, m.cfg.CodexPath, os.Getenv("AGENTFLOW_CODEX_PATH")),
		ClaudePath:       firstNonEmpty(req.ClaudePath, m.cfg.ClaudePath, os.Getenv("AGENTFLOW_CLAUDE_PATH")),
		PiPath:           firstNonEmpty(req.PiPath, m.cfg.PiPath, os.Getenv("AGENTFLOW_PI_PATH")),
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
	uc.Knowledge = m.knowledge
	resume := record.run.ResumeQueued
	service := NewWorkflowRunService(m, uc, req, runID, resume)
	if binding, err := m.startWorkflowExecutionAttempt(&record.run); err != nil {
		if errors.Is(err, coreexecution.ErrCapacityExhausted) {
			m.enqueueLocked(runID)
			m.persistLocked(record.run)
			return
		}
		m.logger.Error("failed to start execution attempt", "run_id", runID, "error", err)
		record.run.Status = corerun.RunFailed
		record.run.FinishedAt = time.Now()
		record.run.Error = err.Error()
		record.run.TerminalError = err.Error()
		record.run.FailureReason = err.Error()
		record.run.QueuedAt = time.Time{}
		record.run.ResumeQueued = false
		m.persistLocked(record.run)
		return
	} else if binding != nil {
		service.BindExecution(binding)
	}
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
