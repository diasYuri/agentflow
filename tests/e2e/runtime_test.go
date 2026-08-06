//go:build e2e

package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRuntime_InteractiveRun(t *testing.T) {
	h := New(t)
	h.Build()

	h.StageFile(t, testFixture(t, "simple-run.yaml"), "simple.yaml")

	res := h.Run("run", "-it", "simple.yaml")
	res.AssertSuccess(t)

	runID := extractRunID(t, res.Stdout)
	runDir := extractRunDir(t, res.Stdout)

	if runID == "" {
		t.Fatal("expected non-empty run_id")
	}
	if runDir == "" {
		t.Fatal("expected non-empty run_dir")
	}

	// Assert run directory exists and contains expected artifacts
	if _, err := os.Stat(runDir); err != nil {
		t.Fatalf("run directory not found: %v", err)
	}
	for _, file := range []string{"run.json", "summary.json", "events.jsonl", "workflow.yaml"} {
		path := filepath.Join(runDir, file)
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("expected %s to exist: %v", path, err)
		}
	}

	// Assert node stdout artifact exists and contains expected output
	stdoutPath := filepath.Join(runDir, "nodes", "hello", "stdout.txt")
	data, err := os.ReadFile(stdoutPath)
	if err != nil {
		t.Fatalf("read stdout artifact: %v", err)
	}
	if !strings.Contains(string(data), "hello world") {
		t.Fatalf("unexpected stdout content: %q", string(data))
	}

	// Assert summary shows success
	summaryPath := filepath.Join(runDir, "summary.json")
	summaryData, err := os.ReadFile(summaryPath)
	if err != nil {
		t.Fatalf("read summary: %v", err)
	}
	if !strings.Contains(string(summaryData), `"status": "success"`) {
		t.Fatalf("expected success in summary: %q", string(summaryData))
	}
}

func TestRuntime_SecretMasking(t *testing.T) {
	h := New(t)
	h.Build()

	secret := "e2e-super-secret-token-12345"
	h.Setenv("AGENTFLOW_E2E_SECRET", secret)

	h.StageFile(t, testFixture(t, "secret-test.yaml"), "secret.yaml")

	res := h.Run("run", "-it", "secret.yaml")
	res.AssertSuccess(t)

	runDir := extractRunDir(t, res.Stdout)
	if runDir == "" {
		t.Fatal("expected non-empty run_dir")
	}

	// stdout must be redacted
	stdoutPath := filepath.Join(runDir, "nodes", "leak", "stdout.txt")
	stdoutData, err := os.ReadFile(stdoutPath)
	if err != nil {
		t.Fatalf("read stdout artifact: %v", err)
	}
	if strings.Contains(string(stdoutData), secret) {
		t.Fatalf("stdout contains unmasked secret: %q", string(stdoutData))
	}
	if !strings.Contains(string(stdoutData), "[REDACTED]") {
		t.Fatalf("stdout does not contain redaction marker: %q", string(stdoutData))
	}

	// summary must not contain the raw secret
	summaryPath := filepath.Join(runDir, "summary.json")
	summaryData, err := os.ReadFile(summaryPath)
	if err != nil {
		t.Fatalf("read summary: %v", err)
	}
	if strings.Contains(string(summaryData), secret) {
		t.Fatalf("summary contains unmasked secret:\n%s", string(summaryData))
	}

	// events must not contain the raw secret
	eventsPath := filepath.Join(runDir, "events.jsonl")
	eventsData, err := os.ReadFile(eventsPath)
	if err != nil {
		t.Fatalf("read events: %v", err)
	}
	if strings.Contains(string(eventsData), secret) {
		t.Fatalf("events contain unmasked secret:\n%s", string(eventsData))
	}
}

func TestRuntime_AgentNodeUsesV2FakeProvider(t *testing.T) {
	h := New(t)
	h.Build()
	h.StageFile(t, testFixture(t, "hello.yaml"), "hello.yaml")
	fake := h.StageFile(t, testFixture(t, "fake-responses.json"), "fake.json")

	result := h.Run("run", "-it", "hello.yaml", "--fake-provider-path", fake)
	result.AssertSuccess(t)
	runDir := extractRunDir(t, result.Stdout)
	events, err := os.ReadFile(filepath.Join(runDir, "events.jsonl"))
	if err != nil {
		t.Fatalf("read events: %v", err)
	}
	for _, kind := range []string{"session.started", "turn.started", "turn.delta", "turn.completed"} {
		if !strings.Contains(string(events), `"type":"`+kind+`"`) {
			t.Fatalf("expected %s event, got:\n%s", kind, events)
		}
	}
	if !strings.Contains(string(events), `"session_id"`) {
		t.Fatalf("expected session metadata, got:\n%s", events)
	}
}

func TestRuntime_DaemonAgentNodeUsesV2FakeProvider(t *testing.T) {
	h := New(t)
	h.Build()
	h.StageFile(t, testFixture(t, "hello.yaml"), "hello.yaml")
	fake := h.StageFile(t, testFixture(t, "fake-responses.json"), "fake.json")
	h.Setenv("AGENTFLOWD_PATH", h.AgentflowdPath)

	start := h.Run("daemon", "start", "--fake-provider-path", fake)
	start.AssertSuccess(t)
	t.Cleanup(func() { h.Run("daemon", "stop") })

	queued := h.Run("run", "hello.yaml")
	queued.AssertSuccess(t)
	runID := extractRunID(t, queued.Stdout)
	runDir := extractRunDir(t, queued.Stdout)
	watch := h.Run("workflow", "watch", runID, "--no-color")
	watch.AssertSuccess(t)
	if !strings.Contains(watch.Stdout, "success") {
		t.Fatalf("expected successful V2 daemon run, got:\n%s", watch.Stdout)
	}
	events, err := os.ReadFile(filepath.Join(runDir, "events.jsonl"))
	if err != nil {
		t.Fatalf("read events: %v", err)
	}
	for _, kind := range []string{"session.started", "turn.started", "turn.delta", "turn.completed"} {
		if !strings.Contains(string(events), `"type":"`+kind+`"`) {
			t.Fatalf("expected %s event, got:\n%s", kind, events)
		}
	}
}

func TestRuntime_V2StepCallerDependencyControlsExecutionOrder(t *testing.T) {
	h := New(t)
	h.Build()
	h.StageFile(t, testFixture(t, "v2-steps-dependencies.yaml"), "steps.yaml")

	result := h.Run("run", "-it", "steps.yaml")
	result.AssertSuccess(t)
	runDir := extractRunDir(t, result.Stdout)
	events, err := os.ReadFile(filepath.Join(runDir, "events.jsonl"))
	if err != nil {
		t.Fatalf("read events: %v", err)
	}
	completed := map[string]int{}
	for index, line := range strings.Split(string(events), "\n") {
		var event struct {
			Type   string `json:"type"`
			NodeID string `json:"node_id"`
		}
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			continue
		}
		if event.Type == "node.completed" {
			completed[event.NodeID] = index
		}
	}
	if completed["prepare"] == 0 || completed["release-build"] == 0 || completed["release-deploy"] == 0 {
		t.Fatalf("missing completion events: %#v\n%s", completed, events)
	}
	if completed["prepare"] >= completed["release-build"] || completed["release-build"] >= completed["release-deploy"] {
		t.Fatalf("unexpected completion order: %#v\n%s", completed, events)
	}
}
