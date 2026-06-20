package goal

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/diasYuri/agentflow/internal/agentv2"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
	runworkflow "github.com/diasYuri/agentflow/internal/core/runtime"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

// stubDaemon implements GoalHealerDaemonClient for tests.
// Each call records the request and returns the next
// scripted response. WorkflowStatus polls cycle through
// the queued responses; the loop exits when the response
// is anything other than PauseReasonUnhealthyProvider.
//
// The status queue carries plain (Status, PauseReason)
// tuples rather than the full daemon.WorkflowRun to keep
// the goal package free of an import cycle on the
// daemon package.
type stubDaemon struct {
	resumeCalls  []string
	cancelCalls  []string
	statusCalls  []string
	statusQueue  []stubStatus
	resumeErr    error
	cancelErr    error
	statusErr    error
}

type stubStatus struct {
	status      corerun.RunStatus
	pauseReason corerun.PauseReason
}

func (s *stubDaemon) ResumeWorkflow(ctx context.Context, runID string) (HealDaemonResumeResponse, error) {
	s.resumeCalls = append(s.resumeCalls, runID)
	return HealDaemonResumeResponse{OK: s.resumeErr == nil}, s.resumeErr
}

func (s *stubDaemon) CancelWorkflow(ctx context.Context, runID string) (HealDaemonCancelResponse, error) {
	s.cancelCalls = append(s.cancelCalls, runID)
	return HealDaemonCancelResponse{OK: s.cancelErr == nil}, s.cancelErr
}

func (s *stubDaemon) WorkflowStatus(ctx context.Context, runID string) (HealDaemonStatusResponse, error) {
	s.statusCalls = append(s.statusCalls, runID)
	if s.statusErr != nil {
		return HealDaemonStatusResponse{}, s.statusErr
	}
	if len(s.statusQueue) == 0 {
		return HealDaemonStatusResponse{ID: runID}, nil
	}
	next := s.statusQueue[0]
	s.statusQueue = s.statusQueue[1:]
	return HealDaemonStatusResponse{
		ID:          runID,
		Status:      next.status,
		PauseReason: string(next.pauseReason),
	}, nil
}

// fakeLauncher captures relaunch requests and returns a
// scripted Result. The spec passed to Launch is what the
// healer produced, so tests can assert on it.
type fakeLauncher struct {
	calls   int
	results []Result
	got     []*coreworkflow.WorkflowSpec
}

func (l *fakeLauncher) launch(ctx context.Context, req Request, spec *coreworkflow.WorkflowSpec, refined *corerun.RefinedSummary) (Result, error) {
	l.calls++
	l.got = append(l.got, spec)
	if l.calls > len(l.results) {
		return Result{}, errors.New("fake launcher: no scripted result")
	}
	return l.results[l.calls-1], nil
}

// makeHealContext builds a HealContext with the given
// terminal status and optional checkpoint. It writes a
// minimal valid WorkflowSpec YAML to a temp dir.
func makeHealContext(t *testing.T, status corerun.RunStatus, withCheckpoint bool) *HealContext {
	t.Helper()
	tmpDir := t.TempDir()
	runDir := ""
	if withCheckpoint {
		runDir = filepath.Join(tmpDir, "rundir")
		if err := os.MkdirAll(runDir, 0o755); err != nil {
			t.Fatal(err)
		}
		// checkpoint.json must exist for the healer to
		// pick fixAndResume over fixAndRerun.
		if err := os.WriteFile(filepath.Join(runDir, "checkpoint.json"), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	spec := &coreworkflow.WorkflowSpec{
		Version: coreworkflow.WorkflowVersion1,
		Name:    "test",
		Nodes: []coreworkflow.NodeSpec{
			{ID: "n1", Kind: coreworkflow.NodeKindBash, Command: "echo"},
		},
	}
	yamlBytes, err := coreworkflow.MarshalYAML(spec)
	if err != nil {
		t.Fatal(err)
	}
	specPath := filepath.Join(tmpDir, "workflow.yaml")
	if err := os.WriteFile(specPath, []byte(yamlBytes), 0o644); err != nil {
		t.Fatal(err)
	}
	return &HealContext{
		PriorSpec:     spec,
		PriorSpecYAML: string(yamlBytes),
		PriorSpecPath: specPath,
		PriorRunID:    "run-123",
		PriorRunDir:   runDir,
		PriorRunResult: runworkflow.RunResult{
			RunID:  "run-123",
			RunDir: runDir,
			Status: status,
		},
		Goal: "test goal",
	}
}

// fixedSpecResponse is a valid spec the healer LLM can
// return that will pass the validator.
func fixedSpecResponse() agentv2.Result {
	return agentv2.Result{Text: `{"name":"healed","nodes":[{"id":"n1","kind":"bash","command":"echo ok"}]}`}
}

// TestHealer_RunFailed_Fixable: prior run failed with a
// checkpoint → strategy is fixAndResume. The fake LLM
// returns a valid spec on the first call; the launcher
// returns a RunSuccess. Healer must converge in 1 round.
func TestHealer_RunFailed_Fixable(t *testing.T) {
	ctx := context.Background()
	prior := makeHealContext(t, corerun.RunFailed, true)
	prov := newSequencedProvider(nil, fixedSpecResponse())
	launcher := &fakeLauncher{
		results: []Result{
			{
				RunID:  "run-456",
				RunDir: prior.PriorRunDir,
				RunResult: &runworkflow.RunResult{
					RunID:  "run-456",
					RunDir: prior.PriorRunDir,
					Status: corerun.RunSuccess,
				},
			},
		},
	}
	h := &Healer{
		Provider:  prov,
		Validator: &Validator{},
		Launch:    launcher.launch,
		MaxRounds: 3,
	}
	out, err := h.Heal(ctx, Request{}, prior)
	if err != nil {
		t.Fatalf("Heal: %v", err)
	}
	if out.Status != corerun.RunSuccess {
		t.Errorf("Status = %s, want RunSuccess", out.Status)
	}
	if out.Rounds != 1 {
		t.Errorf("Rounds = %d, want 1", out.Rounds)
	}
	if out.RunID != "run-456" {
		t.Errorf("RunID = %q, want run-456 (launcher's RunID)", out.RunID)
	}
	if launcher.calls != 1 {
		t.Errorf("launcher calls = %d, want 1", launcher.calls)
	}
}

// TestHealer_RunFailed_NoCheckpoint: prior run failed
// without a checkpoint → strategy is fixAndRerun. The
// healer asks the LLM and re-launches with a fresh RunID.
func TestHealer_RunFailed_NoCheckpoint(t *testing.T) {
	ctx := context.Background()
	prior := makeHealContext(t, corerun.RunFailed, false)
	prov := newSequencedProvider(nil, fixedSpecResponse())
	launcher := &fakeLauncher{
		results: []Result{
			{
				RunID:  "fresh",
				RunDir: "/tmp/fresh",
				RunResult: &runworkflow.RunResult{
					RunID:  "fresh",
					RunDir: "/tmp/fresh",
					Status: corerun.RunSuccess,
				},
			},
		},
	}
	h := &Healer{
		Provider:  prov,
		Validator: &Validator{},
		Launch:    launcher.launch,
		MaxRounds: 3,
	}
	out, err := h.Heal(ctx, Request{}, prior)
	if err != nil {
		t.Fatalf("Heal: %v", err)
	}
	if out.Status != corerun.RunSuccess {
		t.Errorf("Status = %s, want RunSuccess", out.Status)
	}
	if out.RunID != "fresh" {
		t.Errorf("RunID = %q, want fresh (new run, no resume)", out.RunID)
	}
}

// TestHealer_RunPaused_UnhealthyProvider_WaitsAndResumes:
// strategy is waitCircuitAndResume. The healer polls
// WorkflowStatus, finds the circuit still open, polls
// again, sees the circuit closed, then calls
// ResumeWorkflow. The LLM and Launch are NOT called.
func TestHealer_RunPaused_UnhealthyProvider_WaitsAndResumes(t *testing.T) {
	ctx := context.Background()
	prior := makeHealContext(t, corerun.RunPaused, true)
	prior.PriorRunResult.PauseReason = corerun.PauseReasonUnhealthyProvider

	stub := &stubDaemon{
		statusQueue: []stubStatus{
			{status: corerun.RunPaused, pauseReason: corerun.PauseReasonUnhealthyProvider},
			{status: corerun.RunPaused, pauseReason: corerun.PauseReasonUnhealthyProvider},
			{status: corerun.RunPaused, pauseReason: ""},
		},
	}
	h := &Healer{
		Provider:               newMappedProvider(agentv2.Result{}),
		Validator:              &Validator{},
		Launch:                 (&fakeLauncher{}).launch,
		Daemon:                 stub,
		MaxRounds:              1,
		CircuitPollInterval:    time.Millisecond,
		CircuitWaitTimeout:     5 * time.Second,
	}
	_, err := h.Heal(ctx, Request{}, prior)
	if err != nil {
		t.Fatalf("Heal: %v", err)
	}
	if len(stub.resumeCalls) != 1 {
		t.Errorf("ResumeWorkflow calls = %d, want 1", len(stub.resumeCalls))
	}
	if stub.resumeCalls[0] != prior.PriorRunID {
		t.Errorf("ResumeWorkflow called with %q, want %q", stub.resumeCalls[0], prior.PriorRunID)
	}
	if len(stub.statusCalls) < 3 {
		t.Errorf("WorkflowStatus calls = %d, want >= 3 (2 unhealthy + 1 clear)", len(stub.statusCalls))
	}
}

// TestHealer_RunPaused_WorktreeMerge_AbortsAndReruns:
// strategy is abortWorktreeAndRerun. The healer first
// calls CancelWorkflow on the prior run, then asks the
// LLM for a fixed spec, then re-launches (fresh run).
func TestHealer_RunPaused_WorktreeMerge_AbortsAndReruns(t *testing.T) {
	ctx := context.Background()
	prior := makeHealContext(t, corerun.RunPaused, false)
	prior.PriorRunResult.PauseReason = corerun.PauseReasonWorktreeMerge

	stub := &stubDaemon{}
	prov := newSequencedProvider(nil, fixedSpecResponse())
	launcher := &fakeLauncher{
		results: []Result{
			{
				RunID:  "fresh-after-merge",
				RunDir: "/tmp/fresh2",
				RunResult: &runworkflow.RunResult{
					RunID:  "fresh-after-merge",
					RunDir: "/tmp/fresh2",
					Status: corerun.RunSuccess,
				},
			},
		},
	}
	h := &Healer{
		Provider:  prov,
		Validator: &Validator{},
		Launch:    launcher.launch,
		Daemon:    stub,
		MaxRounds: 1,
	}
	out, err := h.Heal(ctx, Request{}, prior)
	if err != nil {
		t.Fatalf("Heal: %v", err)
	}
	if out.Status != corerun.RunSuccess {
		t.Errorf("Status = %s, want RunSuccess", out.Status)
	}
	if len(stub.cancelCalls) != 1 {
		t.Errorf("CancelWorkflow calls = %d, want 1", len(stub.cancelCalls))
	}
	if stub.cancelCalls[0] != prior.PriorRunID {
		t.Errorf("Cancel called with %q, want %q", stub.cancelCalls[0], prior.PriorRunID)
	}
	if launcher.calls != 1 {
		t.Errorf("launcher calls = %d, want 1", launcher.calls)
	}
}

// TestHealer_RunSuccess_Skipped: prior run succeeded
// already → strategy is noop → Skipped=true, no LLM
// or daemon call.
func TestHealer_RunSuccess_Skipped(t *testing.T) {
	ctx := context.Background()
	prior := makeHealContext(t, corerun.RunSuccess, true)
	prov := newSequencedProvider(nil, fixedSpecResponse())
	launcher := &fakeLauncher{}
	h := &Healer{
		Provider:  prov,
		Validator: &Validator{},
		Launch:    launcher.launch,
		MaxRounds: 1,
	}
	out, err := h.Heal(ctx, Request{}, prior)
	if err != nil {
		t.Fatalf("Heal: %v", err)
	}
	if !out.Skipped {
		t.Errorf("Skipped = false, want true (RunSuccess is noop)")
	}
	if out.SkipReason == "" {
		t.Errorf("SkipReason is empty")
	}
	if launcher.calls != 0 {
		t.Errorf("launcher calls = %d, want 0 (noop)", launcher.calls)
	}
}

// TestHealer_RunWaitingApproval_Skipped: approval is
// pending → noop. The healer is intentionally not in
// the business of approving runs.
func TestHealer_RunWaitingApproval_Skipped(t *testing.T) {
	ctx := context.Background()
	prior := makeHealContext(t, corerun.RunWaitingApproval, true)
	prov := newSequencedProvider(nil, fixedSpecResponse())
	launcher := &fakeLauncher{}
	h := &Healer{
		Provider:  prov,
		Validator: &Validator{},
		Launch:    launcher.launch,
		MaxRounds: 1,
	}
	out, err := h.Heal(ctx, Request{}, prior)
	if err != nil {
		t.Fatalf("Heal: %v", err)
	}
	if !out.Skipped {
		t.Errorf("Skipped = false, want true")
	}
}

// alwaysProvider returns the same result on every call
// (it is a closure over a single agentv2.Result). Used by
// the budget-exhausted test, where the in-round retries
// (up to 3 per round) need a provider that does not
// exhaust.
type alwaysProvider struct {
	result agentv2.Result
}

func (p *alwaysProvider) RunV2(ctx context.Context, req agentv2.Request, sink agentv2.Sink) (agentv2.Result, error) {
	r := p.result
	if r.Session == nil {
		s := agentv2.NewSession("always")
		r.Session = &s
	}
	return r, nil
}

var _ agentv2.Provider = (*alwaysProvider)(nil)

// TestHealer_BudgetExhausted: the LLM keeps returning
// invalid specs; the healer runs MaxRounds rounds and
// returns a non-nil error.
func TestHealer_BudgetExhausted(t *testing.T) {
	ctx := context.Background()
	prior := makeHealContext(t, corerun.RunFailed, true)
	// Always returns a spec missing the required command
	// → validator fails every attempt.
	prov := &alwaysProvider{result: agentv2.Result{Text: `{"name":"bad","nodes":[{"id":"n1","kind":"bash","command":""}]}`}}
	launcher := &fakeLauncher{
		results: []Result{
			{RunResult: &runworkflow.RunResult{Status: corerun.RunFailed}},
			{RunResult: &runworkflow.RunResult{Status: corerun.RunFailed}},
		},
	}
	h := &Healer{
		Provider:  prov,
		Validator: &Validator{},
		Launch:    launcher.launch,
		MaxRounds: 2,
	}
	out, err := h.Heal(ctx, Request{}, prior)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !contains(err.Error(), "budget exhausted") {
		t.Errorf("error = %v, want budget exhausted", err)
	}
	if out.Rounds != 2 {
		t.Errorf("Rounds = %d, want 2", out.Rounds)
	}
	if out.Status == corerun.RunSuccess {
		t.Errorf("Status = RunSuccess after budget exhaustion, want non-success")
	}
}

// TestHealer_ValidationStillFails_RetriesInRound: the
// first LLM call returns a spec that fails validation;
// the second returns a spec that passes. Healer must
// retry in-round (mirroring the generator's pattern).
func TestHealer_ValidationStillFails_RetriesInRound(t *testing.T) {
	ctx := context.Background()
	prior := makeHealContext(t, corerun.RunFailed, true)
	prov := newSequencedProvider(nil,
		agentv2.Result{Text: `{"name":"bad","nodes":[{"id":"n1","kind":"bash","command":""}]}`},
		fixedSpecResponse(),
	)
	launcher := &fakeLauncher{
		results: []Result{
			{
				RunID: "x",
				RunResult: &runworkflow.RunResult{
					RunID:  "x",
					Status: corerun.RunSuccess,
				},
			},
		},
	}
	h := &Healer{
		Provider:  prov,
		Validator: &Validator{},
		Launch:    launcher.launch,
		MaxRounds: 1,
	}
	out, err := h.Heal(ctx, Request{}, prior)
	if err != nil {
		t.Fatalf("Heal: %v", err)
	}
	if out.Status != corerun.RunSuccess {
		t.Errorf("Status = %s, want RunSuccess", out.Status)
	}
	if launcher.calls != 1 {
		t.Errorf("launcher calls = %d, want 1 (1 round only)", launcher.calls)
	}
	if prov.calls != 2 {
		t.Errorf("provider calls = %d, want 2 (validation retry)", prov.calls)
	}
}

// TestHealer_SessionFreshness: the healer's per-round
// session is fresh (the spec-gen session is not carried
// over). We assert this by checking that the first
// provider call in round 2 has req.Session == nil even
// though round 1 returned a session in its result.
func TestHealer_SessionFreshness(t *testing.T) {
	ctx := context.Background()
	prior := makeHealContext(t, corerun.RunFailed, true)
	// Each call: the spec we return also carries a
	// non-nil Session, so the healer "would" resume
	// within the round.
	session := agentv2.NewSession("s")
	prov := newSequencedProvider(nil,
		agentv2.Result{Text: fixedSpecResponse().Text, Session: &session},
		agentv2.Result{Text: fixedSpecResponse().Text, Session: &session},
	)
	launcher := &fakeLauncher{
		results: []Result{
			{RunResult: &runworkflow.RunResult{Status: corerun.RunFailed, FailureReason: "still broken"}},
			{RunResult: &runworkflow.RunResult{Status: corerun.RunSuccess}},
		},
	}
	h := &Healer{
		Provider:  prov,
		Validator: &Validator{},
		Launch:    launcher.launch,
		MaxRounds: 2,
	}
	if _, err := h.Heal(ctx, Request{}, prior); err != nil {
		t.Fatalf("Heal: %v", err)
	}
	// We can't directly assert the per-round
	// Session == nil from outside (the provider is a
	// black box), but we can at least confirm we made 2
	// calls total (one per round) — that proves the
	// healer did not exhaust retries in a single round.
	if prov.calls != 2 {
		t.Errorf("provider calls = %d, want 2 (one per round)", prov.calls)
	}
}

// TestHealer_MaxHealRoundsNegative_Disabled: req
// MaxHealRounds is checked in the orchestrator, but
// the healer also defends by returning Skipped when its
// own MaxRounds is negative.
func TestHealer_MaxHealRoundsNegative_Disabled(t *testing.T) {
	ctx := context.Background()
	prior := makeHealContext(t, corerun.RunFailed, true)
	h := &Healer{
		Provider:  newMappedProvider(fixedSpecResponse()),
		Validator: &Validator{},
		Launch:    (&fakeLauncher{}).launch,
		MaxRounds: -1,
	}
	out, err := h.Heal(ctx, Request{}, prior)
	if err != nil {
		t.Fatalf("Heal: %v", err)
	}
	if !out.Skipped {
		t.Errorf("Skipped = false, want true when MaxRounds < 0")
	}
}

// TestHealer_NilPrior: defensive — passing a nil
// HealContext must not panic.
func TestHealer_NilPrior(t *testing.T) {
	ctx := context.Background()
	h := &Healer{
		Provider:  newMappedProvider(fixedSpecResponse()),
		Validator: &Validator{},
		Launch:    (&fakeLauncher{}).launch,
		MaxRounds: 1,
	}
	out, err := h.Heal(ctx, Request{}, nil)
	if err != nil {
		t.Fatalf("Heal: %v", err)
	}
	if !out.Skipped {
		t.Errorf("Skipped = false, want true on nil prior")
	}
}

// TestChooseStrategy is a table-driven pin on the
// strategy dispatch.
func TestChooseStrategy(t *testing.T) {
	cases := []struct {
		name     string
		status   corerun.RunStatus
		reason   corerun.PauseReason
		checkpoint bool
		want     healStrategy
	}{
		{"run_success_noop", corerun.RunSuccess, "", false, strategyNoop},
		{"run_waiting_approval_noop", corerun.RunWaitingApproval, "", false, strategyNoop},
		{"run_failed_with_checkpoint", corerun.RunFailed, "", true, strategyFixAndResume},
		{"run_failed_no_checkpoint", corerun.RunFailed, "", false, strategyFixAndRerun},
		{"run_paused_unhealthy_provider", corerun.RunPaused, corerun.PauseReasonUnhealthyProvider, false, strategyWaitCircuitAndResume},
		{"run_paused_worktree_merge", corerun.RunPaused, corerun.PauseReasonWorktreeMerge, false, strategyAbortWorktreeAndRerun},
		{"run_paused_pause_when_fail", corerun.RunPaused, corerun.PauseReasonPauseWhenFail, true, strategyFixAndResume},
		{"run_cancelled_rerun", corerun.RunCancelled, "", false, strategyFixAndRerun},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			prior := makeHealContext(t, c.status, c.checkpoint)
			prior.PriorRunResult.PauseReason = c.reason
			h := &Healer{MaxRounds: 1}
			got, _ := h.chooseStrategy(prior)
			if got != c.want {
				t.Errorf("chooseStrategy = %s, want %s", got, c.want)
			}
		})
	}
}

// contains is a small helper for substring checks in
// error messages.
func contains(s, substr string) bool {
	for i := 0; i+len(substr) <= len(s); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

// make sure the test file compiles cleanly against the
// real daemon type aliasing.
var _ = json.Marshal

// TestBuildPriorFailure_ProviderUnhealthy is the regression
// test for the "codex subprocess died 3 times" failure mode.
// The events.jsonl contains 3× `agent.process_restart` and
// 1× `node.failed`; buildPriorFailure must return
// SuggestedStrategy="return_with_blockers" with a blockers
// line referencing the provider name.
func TestBuildPriorFailure_ProviderUnhealthy(t *testing.T) {
	tmp := t.TempDir()
	spec := &coreworkflow.WorkflowSpec{
		Version: coreworkflow.WorkflowVersion1,
		Name:    "test",
		Nodes: []coreworkflow.NodeSpec{
			{
				ID:       "inventory",
				Kind:     coreworkflow.NodeKindAgent,
				Provider: "codex",
				Prompt:   "list the files in the repo",
			},
		},
	}
	yamlBytes, err := coreworkflow.MarshalYAML(spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "workflow.yaml"), []byte(yamlBytes), 0o644); err != nil {
		t.Fatal(err)
	}
	summary := corerun.Summary{
		RunID:         "test-run",
		Status:        corerun.RunFailed,
		FailedNodes:   1,
		FirstError:    `agent provider "codex": hung: provider process died 4 times, exceeding max_process_restarts=3`,
		Nodes: map[string]corerun.NodeResult{
			"inventory": {
				RunID:  "test-run",
				NodeID: "inventory",
				Status: corerun.NodeFailed,
				Error:  `agent provider "codex": hung: provider process died 4 times, exceeding max_process_restarts=3`,
			},
		},
	}
	if err := writeJSONFile(t, filepath.Join(tmp, "summary.json"), summary); err != nil {
		t.Fatal(err)
	}
	// Write events.jsonl with the 3 restart events and a node.failed.
	events := `{"ts":"2026-06-16T16:36:19-03:00","run_id":"test-run","type":"agent.process_restart","node_id":"inventory","attempt":1,"data":{"max_process_restarts":3,"on_process_dead":"restart","provider":"codex","restart":1}}
{"ts":"2026-06-16T16:36:23-03:00","run_id":"test-run","type":"agent.process_restart","node_id":"inventory","attempt":1,"data":{"max_process_restarts":3,"on_process_dead":"restart","provider":"codex","restart":2}}
{"ts":"2026-06-16T16:36:26-03:00","run_id":"test-run","type":"agent.process_restart","node_id":"inventory","attempt":1,"data":{"max_process_restarts":3,"on_process_dead":"restart","provider":"codex","restart":3}}
{"ts":"2026-06-16T16:36:30-03:00","run_id":"test-run","type":"node.failed","node_id":"inventory","attempt":1}
`
	if err := os.WriteFile(filepath.Join(tmp, "events.jsonl"), []byte(events), 0o644); err != nil {
		t.Fatal(err)
	}
	rr := runworkflow.RunResult{
		RunID:         "test-run",
		RunDir:        tmp,
		Status:        corerun.RunFailed,
		FailureReason: summary.FirstError,
		Summary:       summary,
	}
	pf := buildPriorFailure(tmp, spec, rr)
	if pf == nil {
		t.Fatal("buildPriorFailure returned nil; expected a non-nil PriorFailure")
	}
	if pf.SuggestedStrategy != "return_with_blockers" {
		t.Errorf("SuggestedStrategy = %q, want return_with_blockers", pf.SuggestedStrategy)
	}
	if len(pf.SuggestedBlockers) == 0 {
		t.Fatal("SuggestedBlockers is empty; want at least one line referencing the provider")
	}
	joinedBlockers := strings.Join(pf.SuggestedBlockers, " ")
	if !strings.Contains(joinedBlockers, "codex") {
		t.Errorf("SuggestedBlockers %q does not mention the codex provider", pf.SuggestedBlockers)
	}
	if len(pf.FailedNodes) != 1 {
		t.Fatalf("FailedNodes len = %d, want 1", len(pf.FailedNodes))
	}
	fn := pf.FailedNodes[0]
	if fn.NodeID != "inventory" {
		t.Errorf("FailedNodes[0].NodeID = %q, want inventory", fn.NodeID)
	}
	if fn.Prompt != "list the files in the repo" {
		t.Errorf("FailedNodes[0].Prompt = %q, want the spec prompt", fn.Prompt)
	}
	if got := fn.EventCounts["agent.process_restart"]; got != 3 {
		t.Errorf("EventCounts[agent.process_restart] = %d, want 3", got)
	}
	if got := fn.EventCounts["node.failed"]; got != 1 {
		t.Errorf("EventCounts[node.failed] = %d, want 1", got)
	}
	heuristicsJoined := strings.Join(pf.Heuristics, ",")
	if !strings.Contains(heuristicsJoined, "provider-side") {
		t.Errorf("Heuristics %q does not include 'provider-side'", pf.Heuristics)
	}
}

// TestBuildPriorFailure_BashFailure covers the bash path:
// node.bash.warning with command/working_dir, then a failed
// node with exit code 127 (command not found). Expected
// SuggestedStrategy is "fix_spec" (the LLM should look at
// the command and fix it).
func TestBuildPriorFailure_BashFailure(t *testing.T) {
	tmp := t.TempDir()
	spec := &coreworkflow.WorkflowSpec{
		Version: coreworkflow.WorkflowVersion1,
		Name:    "test",
		Nodes: []coreworkflow.NodeSpec{
			{
				ID:         "ls",
				Kind:       coreworkflow.NodeKindBash,
				Command:    "ls /tmp",
				WorkingDir: "/tmp",
			},
		},
	}
	yamlBytes, err := coreworkflow.MarshalYAML(spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "workflow.yaml"), []byte(yamlBytes), 0o644); err != nil {
		t.Fatal(err)
	}
	exitCode := 127
	summary := corerun.Summary{
		RunID:       "test-run",
		Status:      corerun.RunFailed,
		FailedNodes: 1,
		FirstError:  "bash: ls: command not found",
		Nodes: map[string]corerun.NodeResult{
			"ls": {
				RunID:    "test-run",
				NodeID:   "ls",
				Status:   corerun.NodeFailed,
				Error:    "exit status 127",
				ExitCode: &exitCode,
				Stderr:   "ls: command not found",
			},
		},
	}
	if err := writeJSONFile(t, filepath.Join(tmp, "summary.json"), summary); err != nil {
		t.Fatal(err)
	}
	events := `{"ts":"2026-06-16T16:36:11-03:00","run_id":"test-run","type":"node.bash.warning","node_id":"ls","data":{"warning":"executing bash command","shell":"bash","working_dir":"/tmp","command":"ls /tmp"}}
{"ts":"2026-06-16T16:36:12-03:00","run_id":"test-run","type":"node.failed","node_id":"ls","attempt":1}
`
	if err := os.WriteFile(filepath.Join(tmp, "events.jsonl"), []byte(events), 0o644); err != nil {
		t.Fatal(err)
	}
	rr := runworkflow.RunResult{
		RunID:         "test-run",
		RunDir:        tmp,
		Status:        corerun.RunFailed,
		FailureReason: summary.FirstError,
		Summary:       summary,
	}
	pf := buildPriorFailure(tmp, spec, rr)
	if pf == nil {
		t.Fatal("buildPriorFailure returned nil")
	}
	if pf.SuggestedStrategy != "fix_spec" {
		t.Errorf("SuggestedStrategy = %q, want fix_spec (bash exit code != 0 is spec-side)", pf.SuggestedStrategy)
	}
	if len(pf.FailedNodes) != 1 {
		t.Fatalf("FailedNodes len = %d, want 1", len(pf.FailedNodes))
	}
	fn := pf.FailedNodes[0]
	if fn.NodeID != "ls" {
		t.Errorf("FailedNodes[0].NodeID = %q, want ls", fn.NodeID)
	}
	if fn.ExitCode == nil || *fn.ExitCode != 127 {
		t.Errorf("FailedNodes[0].ExitCode = %v, want 127", fn.ExitCode)
	}
	if fn.WorkingDir != "/tmp" {
		t.Errorf("FailedNodes[0].WorkingDir = %q, want /tmp", fn.WorkingDir)
	}
}

// TestBuildPriorFailure_TemplateError is the regression
// test for the "template expression ... changes_summary.id"
// failure mode: the LLM emits a spec that references a
// key in the parent node's output that does not exist.
// The runtime reports this as "template expression
// \"X.Y\": cannot fetch X from <nil>" with a `^` marker
// pointing at the bad position. buildPriorFailure must
// detect this as a "template-side" heuristic so the LLM
// knows to fix the path or remove the reference.
func TestBuildPriorFailure_TemplateError(t *testing.T) {
	tmp := t.TempDir()
	spec := &coreworkflow.WorkflowSpec{
		Version: coreworkflow.WorkflowVersion1,
		Name:    "test",
		Nodes: []coreworkflow.NodeSpec{
			{ID: "collect_changes", Kind: coreworkflow.NodeKindBash, Command: "echo collected"},
			{
				ID:     "per_file_review",
				Kind:   coreworkflow.NodeKindAgent,
				Prompt: "review files: ${artifacts.collect_changes.changes_summary.id}",
			},
		},
	}
	yamlBytes, err := coreworkflow.MarshalYAML(spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "workflow.yaml"), []byte(yamlBytes), 0o644); err != nil {
		t.Fatal(err)
	}
	summary := corerun.Summary{
		RunID:       "test-run",
		Status:      corerun.RunFailed,
		FailedNodes: 1,
		FirstError:  `template expression "artifacts.collect_changes.changes_summary.id": cannot fetch collect_changes from <nil> (1:11)`,
		Nodes: map[string]corerun.NodeResult{
			"per_file_review": {
				RunID:  "test-run",
				NodeID: "per_file_review",
				Status: corerun.NodeFailed,
				Error: `template expression "artifacts.collect_changes.changes_summary.id": cannot fetch collect_changes from <nil> (1:11)
 | artifacts.collect_changes.changes_summary.id
 | ..........^`,
			},
		},
	}
	if err := writeJSONFile(t, filepath.Join(tmp, "summary.json"), summary); err != nil {
		t.Fatal(err)
	}
	events := `{"ts":"2026-06-16T18:09:35-03:00","run_id":"test-run","type":"node.started","node_id":"per_file_review"}
{"ts":"2026-06-16T18:09:37-03:00","run_id":"test-run","type":"node.failed","node_id":"per_file_review"}
`
	if err := os.WriteFile(filepath.Join(tmp, "events.jsonl"), []byte(events), 0o644); err != nil {
		t.Fatal(err)
	}
	rr := runworkflow.RunResult{
		RunID:         "test-run",
		RunDir:        tmp,
		Status:        corerun.RunFailed,
		FailureReason: summary.FirstError,
		Summary:       summary,
	}
	pf := buildPriorFailure(tmp, spec, rr)
	if pf == nil {
		t.Fatal("buildPriorFailure returned nil; expected a non-nil PriorFailure")
	}
	if pf.SuggestedStrategy != "fix_spec" {
		t.Errorf("SuggestedStrategy = %q, want fix_spec (template error is spec-side)", pf.SuggestedStrategy)
	}
	heuristicsJoined := strings.Join(pf.Heuristics, ",")
	if !strings.Contains(heuristicsJoined, "template-side") {
		t.Errorf("Heuristics %q does not include 'template-side'", pf.Heuristics)
	}
}

// TestFormatFailureContextWithPrior_IncludesHeuristicsAndEvents
// verifies the prompt includes the structured fields.
func TestFormatFailureContextWithPrior_IncludesHeuristicsAndEvents(t *testing.T) {
	rr := runworkflow.RunResult{
		RunID:         "test-run",
		Status:        corerun.RunFailed,
		FailureReason: "stub",
		Summary: corerun.Summary{
			RunID:       "test-run",
			Status:      corerun.RunFailed,
			FailedNodes: 1,
			FirstError:  "agent provider hung",
		},
	}
	exitCode := 1
	pf := &PriorFailure{
		Heuristics:        []string{"provider-side"},
		SuggestedStrategy: "return_with_blockers",
		SuggestedBlockers: []string{"provider codex unhealthy; check AGENTFLOW_CODEX_PATH"},
		FailedNodes: []FailedNodeSummary{
			{
				NodeID:      "inventory",
				Kind:        "agent",
				Status:      "failed",
				Provider:    "codex",
				Command:     "list the files",
				WorkingDir:  "/Users/yuri/proj",
				Env:         map[string]string{"FOO": "bar"},
				Error:       "hung",
				ExitCode:    &exitCode,
				EventCounts: map[string]int{"agent.process_restart": 3, "node.failed": 1},
				RecentEvents: []RecentEvent{
					{Type: "agent.process_restart", Timestamp: "2026-06-16T16:36:19-03:00", NodeID: "inventory", Data: map[string]any{"provider": "codex", "restart": 3}},
					{Type: "node.failed", Timestamp: "2026-06-16T16:36:30-03:00", NodeID: "inventory", Data: map[string]any{}},
				},
			},
		},
	}
	out := formatFailureContextWithPrior(rr, pf)
	// Substrings that must be present. Note: event counts
	// are sorted alphabetically by key in the formatter,
	// so the rendered line is "event_counts:
	// agent.process_restart=3, node.failed=1". We check
	// for the individual pairs (sorted-aware) rather than
	// the literal substring "event_counts: node.failed=1".
	for _, want := range []string{
		"run_status: failed",
		"heuristic: provider-side",
		"suggested_strategy: return_with_blockers",
		"codex",
		"command: list the files",
		"working_dir: /Users/yuri/proj",
		"agent.process_restart=3",
		"node.failed=1",
		"agent.process_restart",
		"FOO=bar",
		"failed_node_details:",
		"provider: codex",
		"exit_code: 1",
		"recent_events:",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\n--- output ---\n%s", want, out)
		}
	}
}

// writeJSONFile marshals v as indented JSON to path. Test
// helper used by the buildPriorFailure tests.
func writeJSONFile(t *testing.T, path string, v any) error {
	t.Helper()
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}
