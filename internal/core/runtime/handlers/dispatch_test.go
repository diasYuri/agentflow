package handlers

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	coreports "github.com/diasYuri/agentflow/internal/core/ports"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

type mockAgentProvider struct {
	result coreports.AgentResult
	err    error
}

type mockAgentV2Provider struct {
	result   coreports.AgentV2Result
	err      error
	calls    int
	requests []coreports.AgentV2Request
}

type retryingAgentV2Provider struct {
	calls int
}

func (p *retryingAgentV2Provider) RunV2(ctx context.Context, req coreports.AgentV2Request, sink coreports.AgentV2Sink) (coreports.AgentV2Result, error) {
	p.calls++
	if err := sink.Emit(ctx, coreports.AgentV2Event{Kind: "session.started", SessionID: "session-1"}); err != nil {
		return coreports.AgentV2Result{}, err
	}
	if p.calls == 1 {
		return coreports.AgentV2Result{}, errors.New("temporary failure")
	}
	if err := sink.Emit(ctx, coreports.AgentV2Event{Kind: "turn.completed", SessionID: "session-1", Text: "ok"}); err != nil {
		return coreports.AgentV2Result{}, err
	}
	return coreports.AgentV2Result{AgentResult: coreports.AgentResult{Text: "ok"}, Session: &coreports.AgentSession{ID: "session-1", Provider: "fake", Token: "token-1"}}, nil
}

func (m *mockAgentV2Provider) RunV2(ctx context.Context, req coreports.AgentV2Request, sink coreports.AgentV2Sink) (coreports.AgentV2Result, error) {
	m.calls++
	m.requests = append(m.requests, req)
	for _, event := range []coreports.AgentV2Event{
		{Kind: "session.started", SessionID: "session-1"},
		{Kind: "turn.started", SessionID: "session-1", Text: req.Prompt},
		{Kind: "turn.delta", SessionID: "session-1", Text: "streamed"},
		{Kind: "turn.completed", SessionID: "session-1", Text: "streamed"},
	} {
		if err := sink.Emit(ctx, event); err != nil {
			return coreports.AgentV2Result{}, err
		}
	}
	return m.result, m.err
}

func (*mockAgentV2Provider) CanResumeV2() bool { return true }

func (m *mockAgentProvider) Run(_ context.Context, _ coreports.AgentRequest) (coreports.AgentResult, error) {
	return m.result, m.err
}

type mockShellRunner struct {
	result coreports.ShellResult
	err    error
}

func (m *mockShellRunner) Run(_ context.Context, _ coreports.ShellRequest) (coreports.ShellResult, error) {
	return m.result, m.err
}

type mockExtensionRunner struct {
	req    coreports.ExtensionRequest
	result coreports.ExtensionResult
	err    error
}

type memoryCapture struct{ stored int }

func (m *memoryCapture) RetrieveAgentKnowledge(context.Context, coreports.AgentKnowledgeRequest) ([]coreports.AgentKnowledgeItem, bool, string, error) {
	return nil, false, "", nil
}

func (m *memoryCapture) StoreAgentMemory(context.Context, coreports.AgentKnowledgeRequest, string) error {
	m.stored++
	return nil
}

func TestDispatchAgentNodeDoesNotStoreMemoryWithoutWritePermission(t *testing.T) {
	write := false
	memory := &memoryCapture{}
	e := &Executor{svc: Services{Agents: coreports.NewStaticAgentProviderRegistry(map[string]coreports.AgentProvider{"codex": &mockAgentProvider{result: coreports.AgentResult{Text: "output"}}}), Knowledge: memory}}
	state := newExecutionState("run-1", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Version: "1", Name: "test"}}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), e.now())
	state.baseWorkingDir = t.TempDir()
	node := coreworkflow.NodeSpec{ID: "n1", Kind: coreworkflow.NodeKindAgent, Prompt: "hello", Permission: &coreworkflow.PermissionSpec{Write: &write}}
	if _, status, err := dispatchAgentNode(context.Background(), e, state, node, coreworkflow.EvalContext{}, "", nil, nil, nil, 1); err != nil || status != corerun.NodeSuccess {
		t.Fatalf("dispatch = %s, %v", status, err)
	}
	if memory.stored != 0 {
		t.Fatalf("stored memory = %d", memory.stored)
	}
}

func (m *mockExtensionRunner) Run(_ context.Context, req coreports.ExtensionRequest) (coreports.ExtensionResult, error) {
	m.req = req
	return m.result, m.err
}

func (m *mockExtensionRunner) CloseRun(_ context.Context, _ string) error { return nil }

func TestDispatchAgentNodeUsesOnlyTextJSONAndUsage(t *testing.T) {
	// This test pins the runtime contract: dispatchAgentNode must consume
	// only Text, JSON and Usage from the provider result. RawEvents must not
	// affect the functional output.
	provider := &mockAgentProvider{
		result: coreports.AgentResult{
			Text: "plain text",
			RawEvents: []coreports.AgentEvent{
				{Type: "agent_start", Data: map[string]any{"session": "s1"}},
			},
			Usage: &coreports.Usage{InputTokens: 1, OutputTokens: 2, TotalTokens: 3},
		},
	}
	registry := coreports.NewStaticAgentProviderRegistry(map[string]coreports.AgentProvider{
		"pi": provider,
	})

	e := &Executor{svc: Services{Agents: registry}}
	state := newExecutionState("run-1", coreworkflow.ExecutionPlan{
		Workflow: coreworkflow.WorkflowSpec{Version: "1", Name: "test"},
	}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), e.now())
	state.baseWorkingDir = t.TempDir()

	node := coreworkflow.NodeSpec{
		ID:       "n1",
		Kind:     coreworkflow.NodeKindAgent,
		Provider: "pi",
		Prompt:   "hello",
	}
	evalCtx := coreworkflow.EvalContext{}

	out, status, err := dispatchAgentNode(context.Background(), e, state, node, evalCtx, "", nil, nil, nil, 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if status != corerun.NodeSuccess {
		t.Fatalf("expected success, got %s", status)
	}
	if out.Output != "plain text" {
		t.Fatalf("expected text output, got %v", out.Output)
	}

	// JSON path
	provider.result = coreports.AgentResult{
		Text: "ignored",
		JSON: map[string]any{"status": "ok"},
		RawEvents: []coreports.AgentEvent{
			{Type: "agent_start", Data: map[string]any{"session": "s1"}},
		},
		Usage: &coreports.Usage{InputTokens: 4, OutputTokens: 5, TotalTokens: 9},
	}
	out, status, err = dispatchAgentNode(context.Background(), e, state, node, evalCtx, "", nil, nil, nil, 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if status != corerun.NodeSuccess {
		t.Fatalf("expected success, got %s", status)
	}
	m, ok := out.Output.(map[string]any)
	if !ok || m["status"] != "ok" {
		t.Fatalf("expected JSON output, got %v", out.Output)
	}
}

func TestDispatchAgentNodePrefersV2AndPersistsSafeSession(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	events := &testEventSink{}
	v1 := &mockAgentProvider{result: coreports.AgentResult{Text: "v1"}}
	v2 := &mockAgentV2Provider{result: coreports.AgentV2Result{
		AgentResult: coreports.AgentResult{Text: "v2"},
		Session:     &coreports.AgentSession{ID: "session-1", Provider: "fake", Token: "resume-token", Metadata: map[string]any{"unsafe": "ignored"}},
	}}
	e := newTestExecutor(repo, events, nil, map[string]coreports.AgentProvider{"fake": v1}, nil)
	e.svc.AgentV2 = coreports.NewStaticAgentV2ProviderRegistry(map[string]coreports.AgentV2Provider{"fake": v2})
	state := newExecutionState("run-1", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Version: "2", Name: "test"}}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), e.now())
	state.baseWorkingDir = t.TempDir()

	out, status, err := dispatchAgentNode(context.Background(), e, state, coreworkflow.NodeSpec{ID: "agent", Kind: coreworkflow.NodeKindAgent, Provider: "fake", Prompt: "secret prompt"}, coreworkflow.EvalContext{}, "", nil, nil, nil, 1)
	if err != nil || status != corerun.NodeSuccess || out.Output != "v2" {
		t.Fatalf("dispatch = %#v, %s, %v", out, status, err)
	}
	if v2.calls != 1 {
		t.Fatalf("v2 calls = %d, want 1", v2.calls)
	}
	session := state.agentSession("agent", "")
	if session == nil || session.Token != "resume-token" || session.Metadata != nil {
		t.Fatalf("persisted session = %#v", session)
	}
	if len(repo.savedCheckpoints) == 0 || repo.savedCheckpoints[len(repo.savedCheckpoints)-1].AgentSessions["agent"].Token != "resume-token" {
		t.Fatalf("checkpoint did not persist session: %#v", repo.savedCheckpoints)
	}
	var kinds []string
	for _, event := range events.events {
		kinds = append(kinds, event.Type)
		if event.Type == "turn.started" {
			if _, ok := event.Data["text"]; ok {
				t.Fatalf("turn.started persisted prompt: %#v", event.Data)
			}
		}
	}
	if !sameEventKinds(kinds, []string{"session.started", "turn.started", "turn.delta", "turn.completed"}) {
		t.Fatalf("event kinds = %#v", kinds)
	}
}

func TestDispatchAgentNodeUsesV2WithoutV1Provider(t *testing.T) {
	v2 := &mockAgentV2Provider{result: coreports.AgentV2Result{AgentResult: coreports.AgentResult{Text: "v2"}}}
	e := newTestExecutor(newTestRunRepository(t.TempDir()), &testEventSink{}, nil, nil, nil)
	e.svc.AgentV2 = coreports.NewStaticAgentV2ProviderRegistry(map[string]coreports.AgentV2Provider{"v2-only": v2})
	state := newExecutionState("run-1", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Version: "2", Name: "test"}}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), e.now())
	state.baseWorkingDir = t.TempDir()

	out, status, err := dispatchAgentNode(context.Background(), e, state, coreworkflow.NodeSpec{ID: "agent", Kind: coreworkflow.NodeKindAgent, Provider: "v2-only", Prompt: "hello"}, coreworkflow.EvalContext{}, "", nil, nil, nil, 1)
	if err != nil || status != corerun.NodeSuccess || out.Output != "v2" || v2.calls != 1 {
		t.Fatalf("dispatch = %#v, %s, %v; calls=%d", out, status, err, v2.calls)
	}
}

func TestDispatchAgentV2StartsNewSessionWhenResumeUnsupported(t *testing.T) {
	provider := &nonResumingAgentV2Provider{}
	events := &testEventSink{}
	e := newTestExecutor(newTestRunRepository(t.TempDir()), events, nil, nil, nil)
	e.svc.AgentV2 = coreports.NewStaticAgentV2ProviderRegistry(map[string]coreports.AgentV2Provider{"v2": provider})
	state := newExecutionState("run-1", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Version: "2", Name: "test"}}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), e.now())
	state.baseWorkingDir = t.TempDir()
	state.saveAgentSession("agent", "", corerun.AgentSession{ID: "old-session", Provider: "v2", Token: "old-token"})

	_, status, err := dispatchAgentNode(context.Background(), e, state, coreworkflow.NodeSpec{ID: "agent", Kind: coreworkflow.NodeKindAgent, Provider: "v2", Prompt: "hello"}, coreworkflow.EvalContext{}, "", nil, nil, nil, 1)
	if err != nil || status != corerun.NodeSuccess || provider.session != nil {
		t.Fatalf("status=%s err=%v session=%#v", status, err, provider.session)
	}
	if !sameEventKinds(eventKinds(events.events), []string{"session.resume_skipped", "session.started", "turn.completed"}) {
		t.Fatalf("events = %#v", events.events)
	}
}

func TestDispatchAgentV2MapsProviderCancellationToCancelledNode(t *testing.T) {
	provider := &cancelledAgentV2Provider{}
	e := newTestExecutor(newTestRunRepository(t.TempDir()), &testEventSink{}, nil, nil, nil)
	e.svc.AgentV2 = coreports.NewStaticAgentV2ProviderRegistry(map[string]coreports.AgentV2Provider{"v2": provider})
	state := newExecutionState("run-1", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Version: "2", Name: "test"}}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), e.now())
	state.baseWorkingDir = t.TempDir()

	_, status, err := dispatchAgentNode(context.Background(), e, state, coreworkflow.NodeSpec{ID: "agent", Kind: coreworkflow.NodeKindAgent, Provider: "v2", Prompt: "hello"}, coreworkflow.EvalContext{}, "", nil, nil, nil, 1)
	if status != corerun.NodeCancelled || !isProviderCancel(err) || provider.calls != 1 {
		t.Fatalf("status=%s err=%v calls=%d", status, err, provider.calls)
	}
}

func TestDispatchAgentV2RestartsAfterProviderProcessDeath(t *testing.T) {
	provider := &restartingAgentV2Provider{}
	events := &testEventSink{}
	e := newTestExecutor(newTestRunRepository(t.TempDir()), events, nil, nil, nil)
	e.svc.AgentV2 = coreports.NewStaticAgentV2ProviderRegistry(map[string]coreports.AgentV2Provider{"v2": provider})
	state := newExecutionState("run-1", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Version: "2", Name: "test"}}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), e.now())
	state.baseWorkingDir = t.TempDir()
	node := coreworkflow.NodeSpec{ID: "agent", Kind: coreworkflow.NodeKindAgent, Provider: "v2", Prompt: "hello", Resilience: &coreworkflow.ResilienceSpec{MaxProcessRestarts: 1, OnProcessDead: coreworkflow.ResilienceRestart}}

	out, status, err := dispatchAgentNode(context.Background(), e, state, node, coreworkflow.EvalContext{}, "", nil, nil, nil, 1)
	if err != nil || status != corerun.NodeSuccess || out.Output != "recovered" || provider.calls != 2 || state.retries() != 1 {
		t.Fatalf("out=%#v status=%s err=%v calls=%d retries=%d", out, status, err, provider.calls, state.retries())
	}
	if !sameEventKinds(eventKinds(events.events), []string{"agent.process_restart", "turn.retrying"}) {
		t.Fatalf("events = %#v", events.events)
	}
}

type nonResumingAgentV2Provider struct {
	session *coreports.AgentSession
}

type cancelledAgentV2Provider struct {
	calls int
}

type restartingAgentV2Provider struct {
	calls int
}

func (p *restartingAgentV2Provider) RunV2(context.Context, coreports.AgentV2Request, coreports.AgentV2Sink) (coreports.AgentV2Result, error) {
	p.calls++
	if p.calls == 1 {
		return coreports.AgentV2Result{}, coreports.NewProviderError(coreports.ProviderErrorProcessExited, "v2", errors.New("process exited"))
	}
	return coreports.AgentV2Result{AgentResult: coreports.AgentResult{Text: "recovered"}}, nil
}

func (p *cancelledAgentV2Provider) RunV2(context.Context, coreports.AgentV2Request, coreports.AgentV2Sink) (coreports.AgentV2Result, error) {
	p.calls++
	return coreports.AgentV2Result{}, coreports.NewProviderError(coreports.ProviderErrorCancelled, "v2", context.Canceled)
}

func (p *nonResumingAgentV2Provider) RunV2(ctx context.Context, req coreports.AgentV2Request, sink coreports.AgentV2Sink) (coreports.AgentV2Result, error) {
	p.session = req.Session
	if err := sink.Emit(ctx, coreports.AgentV2Event{Kind: "session.started", SessionID: "new-session"}); err != nil {
		return coreports.AgentV2Result{}, err
	}
	if err := sink.Emit(ctx, coreports.AgentV2Event{Kind: "turn.completed", SessionID: "new-session", Text: "ok"}); err != nil {
		return coreports.AgentV2Result{}, err
	}
	return coreports.AgentV2Result{AgentResult: coreports.AgentResult{Text: "ok"}}, nil
}

func eventKinds(events []corerun.Event) []string {
	out := make([]string, 0, len(events))
	for _, event := range events {
		out = append(out, event.Type)
	}
	return out
}

func sameEventKinds(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestDispatchAgentNodeFallsBackToV1(t *testing.T) {
	v1 := &mockAgentProvider{result: coreports.AgentResult{Text: "v1"}}
	e := &Executor{svc: Services{Agents: coreports.NewStaticAgentProviderRegistry(map[string]coreports.AgentProvider{"fake": v1})}}
	state := newExecutionState("run-1", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Version: "1", Name: "test"}}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), e.now())
	state.baseWorkingDir = t.TempDir()
	out, status, err := dispatchAgentNode(context.Background(), e, state, coreworkflow.NodeSpec{ID: "agent", Kind: coreworkflow.NodeKindAgent, Provider: "fake", Prompt: "hello"}, coreworkflow.EvalContext{}, "", nil, nil, nil, 1)
	if err != nil || status != corerun.NodeSuccess || out.Output != "v1" {
		t.Fatalf("dispatch = %#v, %s, %v", out, status, err)
	}
}

func TestResumeAgentNodeUsesPersistedV2Session(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	events := &testEventSink{}
	v2 := &mockAgentV2Provider{result: coreports.AgentV2Result{
		AgentResult: coreports.AgentResult{Text: "resumed"},
		Session:     &coreports.AgentSession{ID: "session-1", Provider: "fake", Token: "new-token"},
	}}
	e := newTestExecutor(repo, events, nil, map[string]coreports.AgentProvider{"fake": &mockAgentProvider{}}, nil)
	e.svc.AgentV2 = coreports.NewStaticAgentV2ProviderRegistry(map[string]coreports.AgentV2Provider{"fake": v2})
	checkpoint := corerun.Checkpoint{
		RunID: "resume-v2", Status: corerun.RunPaused, Cursor: 0, RetryNodeID: "agent", StartedAt: e.now(),
		Workflow: coreworkflow.WorkflowSpec{Version: "2", Name: "resume-v2", Nodes: []coreworkflow.NodeSpec{{ID: "agent", Kind: coreworkflow.NodeKindAgent, Provider: "fake", Prompt: "continue"}}},
		Inputs:   map[string]any{}, Nodes: map[string]corerun.NodeResult{"agent": {RunID: "resume-v2", NodeID: "agent", Status: corerun.NodeFailed}},
		AgentSessions: map[string]corerun.AgentSession{"agent": {ID: "session-1", Provider: "fake", Token: "resume-token", Metadata: map[string]any{"ignored": true}}},
	}
	repo.checkpoints[checkpoint.RunID] = checkpoint
	result, err := e.resume(context.Background(), ExecutionRequest{ResumeRunID: checkpoint.RunID, WorkingDir: t.TempDir()})
	if err != nil || result.Status != corerun.RunSuccess {
		t.Fatalf("resume = %#v, %v", result, err)
	}
	if len(v2.requests) != 1 || v2.requests[0].Session == nil || v2.requests[0].Session.Token != "resume-token" || v2.requests[0].Session.Metadata != nil {
		t.Fatalf("v2 requests = %#v", v2.requests)
	}
	if result.Summary.Nodes["agent"].Output != "resumed" {
		t.Fatalf("result node = %#v", result.Summary.Nodes["agent"])
	}
}

func TestExecuteRetriesV2AgentAndEmitsTurnRetrying(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	events := &testEventSink{}
	provider := &retryingAgentV2Provider{}
	e := newTestExecutor(repo, events, nil, map[string]coreports.AgentProvider{"fake": &mockAgentProvider{}}, nil)
	e.svc.AgentV2 = coreports.NewStaticAgentV2ProviderRegistry(map[string]coreports.AgentV2Provider{"fake": provider})
	plan := mustPlan(t, coreworkflow.WorkflowSpec{Version: "2", Name: "retry-v2", Nodes: []coreworkflow.NodeSpec{{ID: "agent", Kind: coreworkflow.NodeKindAgent, Provider: "fake", Prompt: "retry", Retries: 1}}})
	result, err := Execute(context.Background(), e.svc, ExecutionRequest{RunID: "retry-v2", Plan: plan, Inputs: map[string]any{}, WorkingDir: t.TempDir()})
	if err != nil || result.Status != corerun.RunSuccess || provider.calls != 2 {
		t.Fatalf("execute = %#v, %v, calls=%d", result, err, provider.calls)
	}
	counts := map[string]int{}
	for _, event := range events.events {
		counts[event.Type]++
	}
	if counts["node.retrying"] != 1 || counts["turn.retrying"] != 1 || counts["node.completed"] != 1 {
		t.Fatalf("event counts = %#v", counts)
	}
}

func TestDispatchExtensionNodeUsesBunRPCContract(t *testing.T) {
	dir := t.TempDir()
	extensionDir := filepath.Join(dir, ".agentflow", "extensions", "jira")
	if err := os.MkdirAll(extensionDir, 0o755); err != nil {
		t.Fatal(err)
	}
	scriptPath := filepath.Join(extensionDir, "main.ts")
	if err := os.WriteFile(scriptPath, []byte("export default {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	extensions := &mockExtensionRunner{result: coreports.ExtensionResult{
		Output:   map[string]any{"status": "ok"},
		Stderr:   "log\n",
		ExitCode: 0,
	}}
	e := &Executor{svc: Services{Extensions: extensions}}
	state := newExecutionState("run-1", coreworkflow.ExecutionPlan{
		Workflow: coreworkflow.WorkflowSpec{Version: "1", Name: "test"},
	}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), e.now())
	state.baseWorkingDir = dir

	node := coreworkflow.NodeSpec{
		ID:        "n1",
		Kind:      coreworkflow.NodeKindExtension,
		Extension: "jira",
		Runtime:   "bun",
		Mode:      "server",
		Script:    "main.ts",
		Operation: "lookup",
		With: map[string]any{
			"issue": "AF-123",
		},
	}
	out, status, err := dispatchExtensionNode(context.Background(), e, state, node, coreworkflow.EvalContext{}, "", nil, nil, nil, 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if status != corerun.NodeSuccess {
		t.Fatalf("expected success, got %s", status)
	}
	if out.Stderr != "log\n" {
		t.Fatalf("expected stderr to be preserved, got %q", out.Stderr)
	}
	if extensions.req.Runtime != "bun" || extensions.req.Mode != "server" || extensions.req.Operation != "lookup" {
		t.Fatalf("unexpected extension request: %#v", extensions.req)
	}
	if extensions.req.Script != scriptPath {
		t.Fatalf("expected script %q, got %q", scriptPath, extensions.req.Script)
	}
	withValues := extensions.req.Payload["with"].(map[string]any)
	if withValues["issue"] != "AF-123" {
		t.Fatalf("unexpected with values: %#v", withValues)
	}
}

func TestDispatchTransformNodeChunksAndMapsInput(t *testing.T) {
	e := &Executor{}
	state := newExecutionState("run-1", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Version: "1", Name: "test"}}, map[string]any{"items": []any{"a", "b", "c"}}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), e.now())
	state.baseWorkingDir = t.TempDir()
	node := coreworkflow.NodeSpec{ID: "chunk", Kind: coreworkflow.NodeKindTransform, Operation: "chunk", Input: "${inputs.items}", With: map[string]any{"chunks": 2}}
	out, status, err := dispatchTransformNode(context.Background(), e, state, node, state.evalContext(nil, nil, nil), "", nil, nil, nil, 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if status != corerun.NodeSuccess {
		t.Fatalf("expected success, got %s", status)
	}
	if len(out.Output.([]any)) != 2 {
		t.Fatalf("expected 2 chunks, got %#v", out.Output)
	}
}

func TestDispatchExtensionNodeEvaluatesEnvAndWithTemplates(t *testing.T) {
	dir := t.TempDir()
	extensionDir := filepath.Join(dir, ".agentflow", "extensions", "jira")
	if err := os.MkdirAll(extensionDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extensionDir, "main.ts"), []byte("export default {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	extensions := &mockExtensionRunner{result: coreports.ExtensionResult{Output: map[string]any{"status": "ok"}, ExitCode: 0}}
	e := &Executor{svc: Services{Extensions: extensions}}
	state := newExecutionState("run-1", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Version: "1", Name: "test"}}, map[string]any{"issue": "AF-123"}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), e.now())
	state.baseWorkingDir = dir
	node := coreworkflow.NodeSpec{ID: "n1", Kind: coreworkflow.NodeKindExtension, Extension: "jira", Script: "main.ts", Env: map[string]string{"ISSUE": "${inputs.issue}"}, With: map[string]any{"issue": "${inputs.issue}"}}
	_, status, err := dispatchExtensionNode(context.Background(), e, state, node, state.evalContext(nil, nil, nil), "", nil, nil, nil, 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if status != corerun.NodeSuccess {
		t.Fatalf("expected success, got %s", status)
	}
	if extensions.req.Env["ISSUE"] != "AF-123" {
		t.Fatalf("expected rendered env, got %#v", extensions.req.Env)
	}
	if extensions.req.Payload["with"].(map[string]any)["issue"] != "AF-123" {
		t.Fatalf("expected rendered with payload, got %#v", extensions.req.Payload["with"])
	}
}

func TestDispatchExtensionNodeReportsRunnerError(t *testing.T) {
	dir := t.TempDir()
	extensionDir := filepath.Join(dir, ".agentflow", "extensions", "missingrpc")
	if err := os.MkdirAll(extensionDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extensionDir, "main.ts"), []byte("export default {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e := &Executor{svc: Services{Extensions: &mockExtensionRunner{
		result: coreports.ExtensionResult{ExitCode: -1},
		err:    errors.New("failed to start extension rpc adapter: executable file not found"),
	}}}
	state := newExecutionState("run-1", coreworkflow.ExecutionPlan{
		Workflow: coreworkflow.WorkflowSpec{Version: "1", Name: "test"},
	}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), e.now())
	state.baseWorkingDir = dir

	node := coreworkflow.NodeSpec{
		ID:        "n1",
		Kind:      coreworkflow.NodeKindExtension,
		Extension: "missingrpc",
		Script:    "main.ts",
	}
	_, status, err := dispatchExtensionNode(context.Background(), e, state, node, coreworkflow.EvalContext{}, "", nil, nil, nil, 1)
	if err == nil {
		t.Fatal("expected missing rpc adapter error")
	}
	if status != corerun.NodeFailed {
		t.Fatalf("expected failed status, got %s", status)
	}
	if !strings.Contains(err.Error(), "failed to start extension rpc adapter") {
		t.Fatalf("expected rpc adapter startup error, got %v", err)
	}
}

func TestResolveExtensionDirPrefersWorkingDir(t *testing.T) {
	dir := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	localExtension := filepath.Join(dir, ".agentflow", "extensions", "jira")
	homeExtension := filepath.Join(home, ".agentflow", "extensions", "jira")
	if err := os.MkdirAll(localExtension, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(homeExtension, 0o755); err != nil {
		t.Fatal(err)
	}

	resolved, err := resolveExtensionDir(dir, "jira")
	if err != nil {
		t.Fatal(err)
	}
	if resolved != localExtension {
		t.Fatalf("expected local extension %q, got %q", localExtension, resolved)
	}
}
