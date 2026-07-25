package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/thejerf/suture/v4"

	"github.com/diasYuri/agentflow/internal/agentv2"
	"github.com/diasYuri/agentflow/internal/app/goal"
	"github.com/diasYuri/agentflow/internal/bootstrap"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
	runworkflow "github.com/diasYuri/agentflow/internal/core/runtime"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

// healJobEntry is the in-memory representation of a heal
// job. It mirrors the on-disk marker and carries a copy
// of the relevant fields so the supervisor does not have
// to re-read the marker between status transitions.
type healJobEntry struct {
	job      HealJob
	runDir   string
	notifier chan struct{} // closed when the job reaches a terminal status
}

// HealSupervisor consumes heal jobs and runs them in
// goroutines. Each heal is supervised by a separate
// suture.Service so a panic in one heal does not affect
// other heals or active runs.
//
// The supervisor is the long-lived owner of the heal
// queue; it is started once at daemon boot and stopped
// when the daemon shuts down.
type HealSupervisor struct {
	manager *Manager
	logger  *slogLogger
	sup     serviceAdder // for adding child heal services (the manager's runSupervisor)

	mu   sync.Mutex
	jobs map[string]*healJobEntry
}

// slogLogger is a tiny wrapper so the supervisor can use
// the manager's logger without a hard dependency on
// log/slog in the API signature.
type slogLogger = struct {
	Info  func(string, ...any)
	Warn  func(string, ...any)
	Error func(string, ...any)
}

// NewHealSupervisor constructs a supervisor. The manager
// is wired so the supervisor can update the in-memory
// `healJobs` map and call the heal launch helper.
func NewHealSupervisor(manager *Manager, sup serviceAdder) *HealSupervisor {
	logger := &slogLogger{
		Info:  func(format string, args ...any) { manager.logger.Info("heal: "+format, args...) },
		Warn:  func(format string, args ...any) { manager.logger.Warn("heal: "+format, args...) },
		Error: func(format string, args ...any) { manager.logger.Error("heal: "+format, args...) },
	}
	return &HealSupervisor{
		manager: manager,
		sup:     sup,
		logger:  logger,
		jobs:    map[string]*healJobEntry{},
	}
}

// RegisterHealJob adds a job to the in-memory map and
// writes the on-disk marker atomically. The marker is
// the source of truth across daemon restarts; the
// in-memory map is rebuilt on startup by
// `loadPersistedHealJobs`.
//
// The on-disk marker is written via tmp+rename to
// guarantee atomicity on POSIX. A partial write (e.g.
// the daemon is killed mid-write) leaves no marker on
// disk, which is the safe default — the next daemon
// restart re-loads from a clean state.
func (s *HealSupervisor) RegisterHealJob(job HealJob) (HealJob, error) {
	if job.RunID == "" {
		return HealJob{}, fmt.Errorf("heal job run_id is required")
	}
	if job.MaxRounds == 0 {
		job.MaxRounds = defaultMaxHealRounds
	}
	if job.Status == "" {
		job.Status = HealJobStatusPending
	}
	if job.Version == 0 {
		job.Version = 1
	}
	if job.WorkspaceID == "" {
		job.WorkspaceID = "default"
	}

	runDir := s.resolveRunDir(job.RunID)
	if runDir == "" {
		return HealJob{}, fmt.Errorf("heal job: cannot resolve run dir for run_id %q", job.RunID)
	}

	if err := writeHealMarker(runDir, job); err != nil {
		return HealJob{}, fmt.Errorf("heal job: write marker: %w", err)
	}

	s.mu.Lock()
	s.jobs[job.RunID] = &healJobEntry{
		job:      job,
		runDir:   runDir,
		notifier: make(chan struct{}),
	}
	s.mu.Unlock()

	s.logger.Info("registered heal job for run %q (max_rounds=%d)", job.RunID, job.MaxRounds)
	return job, nil
}

// ListHealJobs returns a snapshot of the in-memory
// heal queue. The slice is a copy; callers can mutate
// without affecting the supervisor.
func (s *HealSupervisor) ListHealJobs() []HealJob {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]HealJob, 0, len(s.jobs))
	for _, e := range s.jobs {
		out = append(out, e.job)
	}
	return out
}

// loadPersistedHealJobs walks the run root and rebuilds
// the in-memory heal queue from any pending markers on
// disk. Called once at daemon startup. The on-disk
// marker always wins over an in-memory record.
func (s *HealSupervisor) loadPersistedHealJobs(runRoot string) error {
	entries, err := os.ReadDir(runRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		// The dynamic subdir is where goal runs land.
		// We scan both `<runRoot>/<runID>/` (file-loaded
		// runs) and `<runRoot>/dynamic/<runID>/` (goal
		// runs).
		scanDirs := []string{filepath.Join(runRoot, e.Name())}
		if e.IsDir() && e.Name() == "dynamic" {
			dynamic, _ := os.ReadDir(filepath.Join(runRoot, e.Name()))
			for _, d := range dynamic {
				scanDirs = append(scanDirs, filepath.Join(runRoot, e.Name(), d.Name()))
			}
		}
		for _, runDir := range scanDirs {
			markerPath := filepath.Join(runDir, "heal.json")
			data, err := os.ReadFile(markerPath)
			if err != nil {
				continue
			}
			var job HealJob
			if jerr := json.Unmarshal(data, &job); jerr != nil {
				s.logger.Warn("invalid heal marker at %s: %v", markerPath, jerr)
				continue
			}
			// A `running` marker on disk means the
			// daemon was killed mid-heal. Recover to
			// `pending` so the next finish dispatches
			// it again.
			if job.Status == HealJobStatusRunning {
				job.Status = HealJobStatusPending
				_ = writeHealMarker(runDir, job)
			}
			if job.Status != HealJobStatusPending {
				continue
			}
			s.mu.Lock()
			s.jobs[job.RunID] = &healJobEntry{
				job:      job,
				runDir:   runDir,
				notifier: make(chan struct{}),
			}
			s.mu.Unlock()
			s.logger.Info("recovered pending heal job for run %q", job.RunID)
		}
	}
	return nil
}

// enqueueOnFinish is called by Manager.finish (and the
// WorkflowRunService.Serve path) when a supervised run
// reaches a terminal state. The supervisor checks
// whether the run has a pending heal job and, if it
// does, dispatches the heal as a supervised service.
func (s *HealSupervisor) enqueueOnFinish(runID string, rr runworkflow.RunResult) {
	s.mu.Lock()
	entry, ok := s.jobs[runID]
	if !ok {
		s.mu.Unlock()
		return
	}
	if entry.job.Status != HealJobStatusPending {
		s.mu.Unlock()
		return
	}
	if !isHealable(rr.Status) {
		// The run finished in RunSuccess or some
		// non-healable state; mark the job done so
		// it does not re-fire.
		entry.job.Status = HealJobStatusDone
		_ = writeHealMarker(entry.runDir, entry.job)
		close(entry.notifier)
		s.mu.Unlock()
		return
	}
	entry.job.Status = HealJobStatusRunning
	entry.job.LastAttemptedAt = time.Now().UTC().Format(time.RFC3339)
	_ = writeHealMarker(entry.runDir, entry.job)
	runDir := entry.runDir
	maxRounds := entry.job.MaxRounds
	refinedSummary := entry.job.RefinedSummary
	goalText := entry.job.GoalText
	providerName := entry.job.Provider
	modelName := entry.job.Model
	s.mu.Unlock()

	// Add a supervised service that runs the heal.
	token := s.sup.Add(newHealService(s, runID, runDir, maxRounds, refinedSummary, goalText, providerName, modelName, rr))
	_ = token // token is unused; the supervisor tracks state via the in-memory map
}

// resolveRunDir maps a runID to its on-disk directory.
// Goal runs land under `<runRoot>/dynamic/<runID>/`
// (mirrors `run.SourceGoal.Subdir()`); file-loaded
// runs land under `<runRoot>/<runID>/`.
func (s *HealSupervisor) resolveRunDir(runID string) string {
	if run, ok := s.manager.WorkflowStatus(runID); ok && run.RunDir != "" {
		return run.RunDir
	}
	candidates := []string{
		filepath.Join(s.manager.cfg.RunRoot, "dynamic", runID),
		filepath.Join(s.manager.cfg.RunRoot, runID),
	}
	for _, p := range candidates {
		if _, err := os.Stat(filepath.Join(p, "workflow.yaml")); err == nil {
			return p
		}
	}
	// Fall back to the dynamic path even if the spec is
	// missing — the heal helper will surface the error.
	return candidates[0]
}

// isHealable mirrors the goal package's predicate.
// Kept as a local copy so the daemon does not import
// the goal package's internal isHealable.
func isHealable(s corerun.RunStatus) bool {
	switch s {
	case corerun.RunFailed, corerun.RunPaused, corerun.RunCancelled, corerun.RunWaitingApproval:
		return true
	default:
		return false
	}
}

// defaultMaxHealRounds mirrors the goal package's
// default. The plan is for goal.MaxHealRounds to be
// exported, but until then we use the daemon's own
// default to avoid the import cycle.
const defaultMaxHealRounds = 2

// writeHealMarker writes the marker to disk atomically
// (tmp file + rename). A nil or empty runDir is an
// error.
func writeHealMarker(runDir string, job HealJob) error {
	if runDir == "" {
		return fmt.Errorf("writeHealMarker: runDir is empty")
	}
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(job, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(runDir, "heal.json.tmp")
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(runDir, "heal.json"))
}

// readHealMarker is a small convenience for tests and
// the supervisor's recovery path. Returns
// (HealJob, true) on success, (zero, false) when the
// marker is missing or invalid.
func readHealMarker(runDir string) (HealJob, bool) {
	data, err := os.ReadFile(filepath.Join(runDir, "heal.json"))
	if err != nil {
		return HealJob{}, false
	}
	var job HealJob
	if err := json.Unmarshal(data, &job); err != nil {
		return HealJob{}, false
	}
	return job, true
}

// healService is the suture.Service that runs a single
// heal round. It is created by enqueueOnFinish and
// supervised by the manager's runSupervisor so a panic
// in one heal does not affect other heals or active
// runs.
type healService struct {
	sup       *HealSupervisor
	runID     string
	runDir    string
	maxRounds int
	refined   *corerun.RefinedSummary
	goalText  string
	provider  string
	model     string
	priorRR   runworkflow.RunResult
}

// newHealService constructs a supervised service for
// one heal. Implements suture.Service via Serve.
func newHealService(sup *HealSupervisor, runID, runDir string, maxRounds int, refined *corerun.RefinedSummary, goalText, provider, model string, priorRR runworkflow.RunResult) *healService {
	return &healService{
		sup:       sup,
		runID:     runID,
		runDir:    runDir,
		maxRounds: maxRounds,
		refined:   refined,
		goalText:  goalText,
		provider:  provider,
		model:     model,
		priorRR:   priorRR,
	}
}

// Serve runs the heal. Returns suture.ErrDoNotRestart
// on success/failure so the supervisor does not retry
// the same heal; a new heal is enqueued only when a new
// supervised run finishes.
func (h *healService) Serve(ctx context.Context) error {
	prior, err := goal.HealContextFromRunDir(h.runDir, h.goalText)
	if err != nil {
		h.sup.markTerminal(h.runID, HealJobStatusExhausted, fmt.Sprintf("rebuild HealContext: %v", err))
		return suture.ErrDoNotRestart
	}
	// Overlay the in-memory job's refined summary and
	// goal text (the marker may not carry them; the
	// marker is best-effort).
	if prior.PriorRefined == nil {
		prior.PriorRefined = h.refined
	}
	if prior.Goal == "" {
		prior.Goal = h.goalText
	}

	providerName := h.provider
	if providerName == "" {
		providerName = "pi"
	}

	providers := bootstrap.AgentV2Providers(bootstrap.RuntimeOptions{
		CodexPath:        h.sup.manager.cfg.CodexPath,
		ClaudePath:       h.sup.manager.cfg.ClaudePath,
		PiPath:           h.sup.manager.cfg.PiPath,
		OpencodePath:     h.sup.manager.cfg.OpencodePath,
		FakeProviderPath: h.sup.manager.cfg.FakeProviderPath,
	})
	provider, ok := providers[providerName]
	if !ok {
		h.sup.markTerminal(h.runID, HealJobStatusExhausted, fmt.Sprintf("provider %q not available", providerName))
		return suture.ErrDoNotRestart
	}

	healer := &goal.Healer{
		Provider:  provider,
		Model:     h.model,
		MaxRounds: h.maxRounds,
		Validator: &goal.Validator{},
		Sink:      goal.NoopSink{},
		Daemon:    newDaemonHealerClient(h.sup.manager),
		Launch:    h.sup.healLaunch,
		OnAttempt: nil,
		OnRound:   nil,
	}
	req := goal.Request{
		Goal:          prior.Goal,
		Provider:      providerName,
		Model:         h.model,
		MaxHealRounds: h.maxRounds,
	}
	out, err := healer.Heal(ctx, req, prior)
	if err != nil {
		h.sup.markTerminal(h.runID, HealJobStatusExhausted, fmt.Sprintf("heal error: %v", err))
		return suture.ErrDoNotRestart
	}
	if out.Status == corerun.RunSuccess || out.Status == corerun.RunRunning {
		h.sup.markTerminal(h.runID, HealJobStatusDone, "")
		return suture.ErrDoNotRestart
	}
	h.sup.markTerminal(h.runID, HealJobStatusExhausted, fmt.Sprintf("final status %s", out.Status))
	return suture.ErrDoNotRestart
}

// markTerminal updates the in-memory entry and the
// on-disk marker to a terminal status, and closes the
// notifier channel so any waiters wake up.
func (s *HealSupervisor) markTerminal(runID string, status HealJobStatus, reason string) {
	s.mu.Lock()
	entry, ok := s.jobs[runID]
	if !ok {
		s.mu.Unlock()
		return
	}
	entry.job.Status = status
	entry.job.Attempts++
	if reason != "" {
		entry.job.LastAttemptedAt = time.Now().UTC().Format(time.RFC3339)
	}
	_ = writeHealMarker(entry.runDir, entry.job)
	close(entry.notifier)
	s.mu.Unlock()
	if reason != "" {
		s.logger.Warn("heal job %q finished with status %s: %s", runID, status, reason)
	} else {
		s.logger.Info("heal job %q finished with status %s", runID, status)
	}
}

// healLaunch is the healer's Launch callback. It
// re-launches a spec by writing it to the run dir and
// invoking the runtime directly (no socket round trip).
// Returns the same `goal.Result` shape the goal
// orchestrator returns.
func (s *HealSupervisor) healLaunch(ctx context.Context, req goal.Request, spec *coreworkflow.WorkflowSpec, refined *corerun.RefinedSummary) (goal.Result, error) {
	if spec == nil {
		return goal.Result{}, fmt.Errorf("heal launch: spec is nil")
	}
	// Resolve the run dir. fixAndResume reuses the
	// prior runID; fixAndRerun (and the others) get
	// a fresh runID.
	runID := req.RunID
	if runID == "" {
		runID = runworkflow.NewRunID(spec.Name, time.Now())
	}
	runDir := filepath.Join(s.manager.cfg.RunRoot, corerun.SourceGoal.Subdir(), runID)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return goal.Result{}, fmt.Errorf("heal launch: mkdir: %w", err)
	}
	yamlBytes, err := coreworkflow.MarshalYAML(spec)
	if err != nil {
		return goal.Result{}, fmt.Errorf("heal launch: marshal: %w", err)
	}
	specPath := filepath.Join(runDir, "workflow.yaml")
	if err := os.WriteFile(specPath, []byte(yamlBytes), 0o644); err != nil {
		return goal.Result{}, fmt.Errorf("heal launch: write spec: %w", err)
	}

	uc, err := bootstrap.NewRunWorkflowUseCase(bootstrap.RuntimeOptions{
		CodexPath:        s.manager.cfg.CodexPath,
		ClaudePath:       s.manager.cfg.ClaudePath,
		PiPath:           s.manager.cfg.PiPath,
		OpencodePath:     s.manager.cfg.OpencodePath,
		FakeProviderPath: s.manager.cfg.FakeProviderPath,
		RunRoot:          s.manager.cfg.RunRoot,
		Workflows:        s.manager.workflowRepo,
		EventsJSONL:      filepath.Join(runDir, "events.jsonl"),
	})
	if err != nil {
		return goal.Result{}, fmt.Errorf("heal launch: build use case: %w", err)
	}

	tag := req.Tag
	if tag == "" && refined != nil && refined.Slug != "" {
		tag = "goal:" + refined.Slug
	}
	runResult, err := uc.Run(ctx, runworkflow.RunOptions{
		WorkflowRef:           specPath,
		RunID:                 runID,
		Inputs:                req.Inputs,
		Vars:                  req.Vars,
		WorkingDir:            req.WorkingDir,
		Tag:                   tag,
		Source:                corerun.SourceGoal,
		GoalText:              req.Goal,
		RefinedGoal:           refined,
		GeneratedWorkflowPath: specPath,
	})
	if err != nil {
		return goal.Result{}, fmt.Errorf("heal launch: use case run: %w", err)
	}
	res := goal.Result{
		Refined:   refined,
		Spec:      spec,
		SpecYAML:  yamlBytes,
		SpecPath:  specPath,
		RunID:     runID,
		RunDir:    runDir,
		RunResult: &runResult,
	}
	return res, nil
}

// newDaemonHealerClient wraps the manager so it
// satisfies goal.GoalHealerDaemonClient. The wrapper
// uses the manager's own daemon client (or, when
// unavailable, a noop client) so the healer's
// waitCircuitAndResume / abortWorktreeAndRerun
// strategies can talk to the running daemon over its
// own loopback socket.
func newDaemonHealerClient(m *Manager) *daemonHealerClient {
	return &daemonHealerClient{manager: m}
}

// daemonHealerClient is a thin adapter from
// goal.GoalHealerDaemonClient to the manager. The
// manager already has a daemon client; we delegate
// rather than create a new one.
type daemonHealerClient struct {
	manager *Manager
}

// ResumeWorkflow calls the manager's resume action. The
// signature is the same as daemon.Client.ResumeWorkflow;
// when the manager is nil (in tests) it returns an
// error.
func (d *daemonHealerClient) ResumeWorkflow(ctx context.Context, runID string) (goal.HealDaemonResumeResponse, error) {
	if d == nil || d.manager == nil {
		return goal.HealDaemonResumeResponse{}, fmt.Errorf("daemon healer: no manager")
	}
	_, err := d.manager.ResumeWorkflow(runID)
	if err != nil {
		return goal.HealDaemonResumeResponse{OK: false}, err
	}
	return goal.HealDaemonResumeResponse{OK: true}, nil
}

// CancelWorkflow cancels a run via the manager.
func (d *daemonHealerClient) CancelWorkflow(ctx context.Context, runID string) (goal.HealDaemonCancelResponse, error) {
	if d == nil || d.manager == nil {
		return goal.HealDaemonCancelResponse{}, fmt.Errorf("daemon healer: no manager")
	}
	_, err := d.manager.CancelWorkflow(runID)
	if err != nil {
		return goal.HealDaemonCancelResponse{OK: false}, err
	}
	return goal.HealDaemonCancelResponse{OK: true}, nil
}

// WorkflowStatus returns a status snapshot for a run.
func (d *daemonHealerClient) WorkflowStatus(ctx context.Context, runID string) (goal.HealDaemonStatusResponse, error) {
	if d == nil || d.manager == nil {
		return goal.HealDaemonStatusResponse{}, fmt.Errorf("daemon healer: no manager")
	}
	run, ok := d.manager.WorkflowStatus(runID)
	if !ok {
		return goal.HealDaemonStatusResponse{}, fmt.Errorf("daemon healer: run %q not found", runID)
	}
	return goal.HealDaemonStatusResponse{
		ID:          run.ID,
		Status:      run.Status,
		PauseReason: run.PauseReason,
	}, nil
}

// Verify that the adapters satisfy the interface.
// (Compile-time check.)
var _ goal.GoalHealerDaemonClient = (*daemonHealerClient)(nil)

// The following blank imports keep go vet happy when
// only some of the new code is in use.
var _ = agentv2.NoopSink{}
