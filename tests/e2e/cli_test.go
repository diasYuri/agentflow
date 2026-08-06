//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLI_ValidateV2Samples(t *testing.T) {
	h := New(t)
	h.Build()

	root := repoRoot(t)
	for _, sample := range []string{"v2-intro.yaml", "v2-steps.yaml"} {
		t.Run(sample, func(t *testing.T) {
			wf := h.StageFile(t, filepath.Join(root, "samples", "workflows", sample), sample)
			res := h.Run("validate", wf)
			res.AssertSuccess(t)
			if !strings.Contains(res.Stdout, "valid:") {
				t.Fatalf("expected validation success message, got:\n%s", res.Stdout)
			}
		})
	}
}

func TestCLI_GraphSample(t *testing.T) {
	h := New(t)
	h.Build()

	root := repoRoot(t)
	wf := h.StageFile(t, filepath.Join(root, "samples", "workflows", "local-health-check.yaml"), "local-health-check.yaml")

	res := h.Run("graph", wf, "--format", "mermaid")
	res.AssertSuccess(t)

	wantSubstrings := []string{
		"graph TD",
		"list_module --> run_tests",
		"run_tests --> tests_failed",
		"run_tests --> done",
		"tests_failed --> done",
	}
	for _, want := range wantSubstrings {
		if !strings.Contains(res.Stdout, want) {
			t.Fatalf("expected graph output to contain %q, got:\n%s", want, res.Stdout)
		}
	}
}

func TestCLI_DryRunResolvesInputs(t *testing.T) {
	h := New(t)
	h.Build()

	root := repoRoot(t)
	wf := h.StageFile(t, filepath.Join(root, "samples", "workflows", "v2-intro.yaml"), "v2-intro.yaml")

	res := h.Run("dry-run", wf, "--input", "name=tester")
	res.AssertSuccess(t)

	if !strings.Contains(res.Stdout, "\"inputs\"") {
		t.Fatalf("expected inputs in dry-run output, got:\n%s", res.Stdout)
	}
	if !strings.Contains(res.Stdout, "\"name\": \"tester\"") {
		t.Fatalf("expected resolved input value, got:\n%s", res.Stdout)
	}
	if !strings.Contains(res.Stdout, "\"workflow\": \"v2-intro\"") {
		t.Fatalf("expected workflow name, got:\n%s", res.Stdout)
	}
}

func TestCLI_RunDryRunDoesNotPersistDaemonState(t *testing.T) {
	h := New(t)
	h.Build()
	h.Setenv("AGENTFLOWD_PATH", h.AgentflowdPath)

	start := h.Run("daemon", "start")
	start.AssertSuccess(t)
	if !strings.Contains(start.Stdout, "agentflowd started") {
		t.Fatalf("expected ready daemon output, got:\n%s", start.Stdout)
	}
	t.Cleanup(func() {
		h.Run("daemon", "stop")
	})
	status := h.Run("daemon", "status")
	status.AssertSuccess(t)
	if !strings.Contains(status.Stdout, "running: true") {
		t.Fatalf("expected running daemon status, got:\n%s", status.Stdout)
	}

	wf := h.StageFile(t, testFixture(t, "simple-run.yaml"), "simple-run.yaml")

	res := h.Run("run", wf, "--dry-run")
	res.AssertSuccess(t)
	if !strings.Contains(res.Stdout, "\"workflow\": \"simple-run\"") {
		t.Fatalf("expected dry-run plan output, got:\n%s", res.Stdout)
	}

	list := h.Run("workflow", "runs", "--no-color")
	list.AssertSuccess(t)
	if !strings.Contains(list.Stdout, "No workflow runs") {
		t.Fatalf("expected daemon run list to remain empty, got:\n%s", list.Stdout)
	}

	runRoot := filepath.Join(h.Home, ".agentflow", "runs")
	entries, err := os.ReadDir(runRoot)
	if err != nil {
		t.Fatalf("read run root %s: %v", runRoot, err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected no run directories in %s, found %d", runRoot, len(entries))
	}
}

func TestCLI_V2WorkflowExecutesForegroundAndDaemon(t *testing.T) {
	h := New(t)
	h.Build()
	root := repoRoot(t)
	wf := h.StageFile(t, filepath.Join(root, "samples", "workflows", "v2-intro.yaml"), "v2-intro.yaml")

	foreground := h.Run("run", "-it", wf, "--input", "name=Ana")
	foreground.AssertSuccess(t)
	foregroundDir := extractRunDir(t, foreground.Stdout)
	outputs, err := os.ReadFile(filepath.Join(foregroundDir, "artifacts", "workflow", "outputs.json"))
	if err != nil {
		t.Fatalf("read foreground workflow outputs: %v", err)
	}
	if !strings.Contains(string(outputs), "Olá, Ana!") {
		t.Fatalf("unexpected foreground outputs: %s", outputs)
	}

	h.Setenv("AGENTFLOWD_PATH", h.AgentflowdPath)
	start := h.Run("daemon", "start")
	start.AssertSuccess(t)
	t.Cleanup(func() { h.Run("daemon", "stop") })

	queued := h.Run("run", wf, "--input", "name=Ana")
	queued.AssertSuccess(t)
	runID := extractRunID(t, queued.Stdout)
	watch := h.Run("workflow", "watch", runID, "--no-color")
	watch.AssertSuccess(t)
	if !strings.Contains(watch.Stdout, "success") {
		t.Fatalf("expected daemon V2 workflow success, got:\n%s", watch.Stdout)
	}
	artifacts := h.Run("workflow", "artifacts", runID)
	artifacts.AssertSuccess(t)
	if !strings.Contains(artifacts.Stdout, "workflow/outputs.json") {
		t.Fatalf("expected daemon output artifact, got:\n%s", artifacts.Stdout)
	}
}

func TestCLI_GoalV2FakeProviderPersistsDynamicWorkflow(t *testing.T) {
	h := New(t)
	h.Build()
	root := repoRoot(t)
	fake := h.StageFile(t, filepath.Join(root, "samples", "goals", "fake-provider-v2.json"), "fake-goal.json")

	result := h.Run("goal", "print a deterministic message", "--orchestrator", "fake", "--fake-provider-path", fake, "--non-interactive", "--yes", "--dry-run")
	result.AssertSuccess(t)
	if !strings.Contains(result.Stdout, "Goal refined: Fake V2 goal") || !strings.Contains(result.Stdout, "Workflow generated") {
		t.Fatalf("unexpected goal output:\n%s", result.Stdout)
	}
	dynamicRoot := filepath.Join(h.Home, ".agentflow", "runs", "dynamic")
	entries, err := os.ReadDir(dynamicRoot)
	if err != nil || len(entries) != 1 {
		t.Fatalf("dynamic workflows = %#v, %v", entries, err)
	}
	spec, err := os.ReadFile(filepath.Join(dynamicRoot, entries[0].Name(), "workflow.yaml"))
	if err != nil || !strings.Contains(string(spec), "fake-v2-goal") {
		t.Fatalf("generated workflow = %q, %v", spec, err)
	}
}
