package chatagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diasYuri/agentflow/internal/app"
	"github.com/diasYuri/agentflow/internal/daemon"
)

func TestShouldHandleProjectReaderBranching(t *testing.T) {
	t.Run("root_not_configured", func(t *testing.T) {
		reader := &ProjectReader{}
		if _, err := reader.List(""); err == nil || !strings.Contains(err.Error(), "project: root is not configured") {
			t.Fatalf("expected root not configured error, got %v", err)
		}
	})

	t.Run("list_directory_entries_are_sorted_and_denied_paths_are_skipped", func(t *testing.T) {
		root := t.TempDir()
		mustWriteFile(t, filepath.Join(root, "b.txt"), "b")
		mustWriteFile(t, filepath.Join(root, "a.txt"), "a")
		mustWriteFile(t, filepath.Join(root, ".git", "hidden.txt"), "hidden")
		mustWriteFile(t, filepath.Join(root, ".agentflow", "runs", "hidden.txt"), "hidden")
		mustWriteFile(t, filepath.Join(root, "nested", "child.txt"), "child")

		reader := &ProjectReader{
			Root:           root,
			MaxListEntries: 0,
			DeniedPrefixes: append([]string(nil), defaultDeniedPrefixes...),
		}

		entries, err := reader.List("")
		if err != nil {
			t.Fatalf("list root: %v", err)
		}
		if len(entries) != 4 {
			t.Fatalf("expected 4 visible entries, got %+v", entries)
		}
		if entries[0].Path != ".agentflow" || entries[1].Path != "a.txt" || entries[2].Path != "b.txt" || entries[3].Path != "nested" {
			t.Fatalf("entries not sorted or denied entries leaked: %+v", entries)
		}

		nested, err := reader.List("nested")
		if err != nil {
			t.Fatalf("list nested: %v", err)
		}
		if len(nested) != 1 || nested[0].Path != "nested/child.txt" {
			t.Fatalf("unexpected nested entries: %+v", nested)
		}
	})

	t.Run("list_returns_error_when_target_is_not_a_directory", func(t *testing.T) {
		rootFile := filepath.Join(t.TempDir(), "project.txt")
		mustWriteFile(t, rootFile, "project")
		reader := &ProjectReader{Root: rootFile}
		if _, err := reader.List(""); err == nil || !strings.Contains(err.Error(), "list") {
			t.Fatalf("expected list error, got %v", err)
		}
	})

	t.Run("read_reports_missing_directory_permission_and_truncation_cases", func(t *testing.T) {
		root := t.TempDir()
		mustWriteFile(t, filepath.Join(root, "small.txt"), "hello")
		mustWriteFile(t, filepath.Join(root, "large.txt"), "abcdef")
		mustWriteFile(t, filepath.Join(root, "secret.txt"), "hidden")
		if err := os.Chmod(filepath.Join(root, "secret.txt"), 0o000); err != nil {
			t.Fatalf("chmod secret: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(filepath.Join(root, "secret.txt"), 0o600) })

		reader := &ProjectReader{Root: root, MaxFileBytes: 4, DeniedPrefixes: append([]string(nil), defaultDeniedPrefixes...)}

		if _, err := reader.Read("missing.txt"); err == nil || !strings.Contains(err.Error(), "stat missing.txt") {
			t.Fatalf("expected stat error, got %v", err)
		}
		if _, err := reader.Read("."); err == nil || !strings.Contains(err.Error(), "read") || !strings.Contains(err.Error(), "is a directory") {
			t.Fatalf("expected directory error, got %v", err)
		}
		if _, err := reader.Read(".git/config"); !errors.Is(err, ErrPathDenied) {
			t.Fatalf("expected denied error for git path, got %v", err)
		}
		if _, err := reader.Read("secret.txt"); err == nil || !strings.Contains(err.Error(), "open secret.txt") {
			t.Fatalf("expected open error for unreadable file, got %v", err)
		}

		file, err := reader.Read("large.txt")
		if err != nil {
			t.Fatalf("read large: %v", err)
		}
		if !file.Truncated || file.Content != "abcd" || file.Size != 6 {
			t.Fatalf("unexpected truncated file: %+v", file)
		}

		unbounded := &ProjectReader{Root: root, MaxFileBytes: 0}
		small, err := unbounded.Read("small.txt")
		if err != nil {
			t.Fatalf("read small: %v", err)
		}
		if small.Content != "hello" || small.Truncated {
			t.Fatalf("unexpected small file: %+v", small)
		}
	})

	t.Run("search_handles_limits_denials_missing_targets_and_root_resolution", func(t *testing.T) {
		root := t.TempDir()
		mustWriteFile(t, filepath.Join(root, "match.txt"), "needle")

		reader := &ProjectReader{Root: root, MaxMatches: 0, MaxFileBytes: 0}
		if _, err := reader.Search("", ""); err == nil || !strings.Contains(err.Error(), "search: needle is required") {
			t.Fatalf("expected needle error, got %v", err)
		}

		matches, err := reader.Search("", "needle")
		if err != nil {
			t.Fatalf("search default limits: %v", err)
		}
		if len(matches) != 1 || matches[0].Path != "match.txt" || matches[0].Line != 1 {
			t.Fatalf("unexpected default search matches: %+v", matches)
		}

		limitedRoot := t.TempDir()
		mustWriteFile(t, filepath.Join(limitedRoot, ".git", "secret.txt"), "needle")
		mustWriteFile(t, filepath.Join(limitedRoot, "big.txt"), strings.Repeat("x", 260*1024))
		mustWriteFile(t, filepath.Join(limitedRoot, "a-long.txt"), strings.Repeat("y", 241)+"needle")

		limited := &ProjectReader{
			Root:           limitedRoot,
			MaxMatches:     1,
			MaxFileBytes:   256,
			DeniedPrefixes: append([]string(nil), defaultDeniedPrefixes...),
		}
		matches, err = limited.Search("", "needle")
		if err != nil {
			t.Fatalf("search limited: %v", err)
		}
		if len(matches) != 1 || matches[0].Path != "a-long.txt" || !strings.HasPrefix(matches[0].Text, strings.Repeat("y", 240)) || !strings.HasSuffix(matches[0].Text, "...") {
			t.Fatalf("unexpected limited search matches: %+v", matches)
		}

		// The cwd-dependent Getwd failure path inside resolve is not
		// reproducible in this sandbox without destabilizing the test process.

		// The WalkDir error branch is not reliably reproducible here without
		// depending on filesystem-specific permission behavior.
	})
}

func TestShouldCoverProjectReaderHelpers(t *testing.T) {
	reader := &ProjectReader{
		DeniedPrefixes: []string{"foo/", ""},
	}
	if reader.isDenied("") {
		t.Fatal("expected empty path to be allowed")
	}
	if !reader.isDenied("foo/bar") {
		t.Fatal("expected trailing slash prefix to match nested path")
	}
	if got := joinRel("", "child"); got != "child" {
		t.Fatalf("joinRel empty parent = %q, want child", got)
	}
	if got := joinRel("parent", "child"); got != "parent/child" {
		t.Fatalf("joinRel nested parent = %q, want parent/child", got)
	}
	if got := truncateLine("short"); got != "short" {
		t.Fatalf("truncateLine short = %q", got)
	}
	longLine := strings.Repeat("x", 240) + "tail"
	if got := truncateLine(longLine); got != strings.Repeat("x", 240)+"..." {
		t.Fatalf("truncateLine long = %q", got)
	}
}

func TestShouldCoverWorkflowDefinitionHelpers(t *testing.T) {
	ctx := context.Background()

	if detail, ok, err := describeLocalWorkflowDefinition(ctx, nil, "build"); err != nil || ok || detail.Definition.ID != "" {
		t.Fatalf("nil environment should short-circuit, got detail=%+v ok=%v err=%v", detail, ok, err)
	}

	if detail, ok, err := describeLocalWorkflowDefinition(ctx, &ToolEnvironment{}, "build"); err != nil || ok || detail.Definition.ID != "" {
		t.Fatalf("empty project path should short-circuit, got detail=%+v ok=%v err=%v", detail, ok, err)
	}

	dir := t.TempDir()
	if detail, ok, err := describeLocalWorkflowDefinition(ctx, &ToolEnvironment{ProjectPath: dir}, "missing"); err != nil || ok || detail.Definition.ID != "" {
		t.Fatalf("missing local definition should return false,nil, got detail=%+v ok=%v err=%v", detail, ok, err)
	}

	defs := &fakeDefinitions{def: daemon.WorkflowDefinitionResponse{WorkflowDefinition: daemon.WorkflowDefinition{ID: "wf-1"}}}
	env := &ToolEnvironment{Definitions: defs}

	if def, ok, err := loadWorkflowDefinitionForTool(ctx, nil, "wf-1"); err != nil || ok || def.ID != "" {
		t.Fatalf("nil environment should skip loading, got def=%+v ok=%v err=%v", def, ok, err)
	}

	if def, ok, err := loadWorkflowDefinitionForTool(ctx, env, "wf-1"); err != nil || !ok || def.ID != "wf-1" {
		t.Fatalf("expected daemon definition, got def=%+v ok=%v err=%v", def, ok, err)
	}

	if def, ok, err := loadWorkflowDefinitionForTool(ctx, &ToolEnvironment{}, "wf-1"); err != nil || ok || def.ID != "" {
		t.Fatalf("missing daemon client should short-circuit, got def=%+v ok=%v err=%v", def, ok, err)
	}

	defs.err = errors.New("boom")
	if _, _, err := loadWorkflowDefinitionForTool(ctx, env, "wf-1"); err == nil || !strings.Contains(err.Error(), "load workflow definition wf-1: boom") {
		t.Fatalf("expected wrapped load error, got %v", err)
	}
}

func TestShouldListDaemonWorkflowsWhenMultipleDefinitionsAreReturned(t *testing.T) {
	defs := &fakeDefinitions{resp: daemon.WorkflowDefinitionsResponse{
		Definitions: []daemon.WorkflowDefinitionSummary{
			{ID: "z", Name: "Zulu", Description: "late"},
			{ID: "a", Name: "Alpha", Description: "early"},
		},
	}}

	out, err := listDaemonWorkflows(context.Background(), &ToolEnvironment{Definitions: defs})
	if err != nil {
		t.Fatalf("list daemon workflows: %v", err)
	}
	if len(out) != 2 || out[0].Name != "Alpha" || out[1].Name != "Zulu" {
		t.Fatalf("expected sorted daemon summaries, got %+v", out)
	}
}

func TestShouldHandleScheduleToolValidationAndDispatcherBranches(t *testing.T) {
	ctx := context.Background()

	t.Run("list_requires_registry", func(t *testing.T) {
		tool := findTool(t, BuildTools(&ToolEnvironment{}), "agentflow.schedule_list")
		if _, err := tool.Invoke(ctx, nil); err == nil || !strings.Contains(err.Error(), "schedule registry is not configured") {
			t.Fatalf("expected missing registry error, got %v", err)
		}
	})

	t.Run("list_wraps_backend_errors", func(t *testing.T) {
		tool := findTool(t, BuildTools(&ToolEnvironment{Schedules: &fakeSchedules{listErr: errors.New("boom")}}), "agentflow.schedule_list")
		if _, err := tool.Invoke(ctx, nil); err == nil || !strings.Contains(err.Error(), "list schedules: boom") {
			t.Fatalf("expected wrapped list error, got %v", err)
		}
	})

	t.Run("decode_errors_are_returned", func(t *testing.T) {
		tool := findTool(t, BuildTools(&ToolEnvironment{Schedules: &fakeSchedules{}}), "agentflow.schedule_list")
		if _, err := tool.Invoke(ctx, json.RawMessage(`{"extra":true}`)); err == nil || !strings.Contains(err.Error(), "decode tool input") {
			t.Fatalf("expected decode error, got %v", err)
		}

		tool = findTool(t, BuildTools(&ToolEnvironment{Schedules: &fakeSchedules{}}), "agentflow.schedule_add")
		if _, err := tool.Invoke(ctx, json.RawMessage(`{"workflow_ref":"wf","extra":true,"every":"15m"}`)); err == nil || !strings.Contains(err.Error(), "decode tool input") {
			t.Fatalf("expected decode error, got %v", err)
		}

		tool = findTool(t, BuildTools(&ToolEnvironment{Schedules: &fakeSchedules{}}), "agentflow.schedule_remove")
		if _, err := tool.Invoke(ctx, json.RawMessage(`{"id":"s1","extra":true}`)); err == nil || !strings.Contains(err.Error(), "decode tool input") {
			t.Fatalf("expected decode error, got %v", err)
		}

		tool = findTool(t, BuildTools(&ToolEnvironment{Schedules: &fakeSchedules{}}), "agentflow.schedule_tick")
		if _, err := tool.Invoke(ctx, json.RawMessage(`{"extra":true}`)); err == nil || !strings.Contains(err.Error(), "decode tool input") {
			t.Fatalf("expected decode error, got %v", err)
		}
	})

	t.Run("add_requires_registry_and_inputs", func(t *testing.T) {
		if _, err := findTool(t, BuildTools(&ToolEnvironment{}), "agentflow.schedule_add").Invoke(ctx, nil); err == nil || !strings.Contains(err.Error(), "schedule registry is not configured") {
			t.Fatalf("expected missing registry error, got %v", err)
		}

		tool := findTool(t, BuildTools(&ToolEnvironment{Schedules: &fakeSchedules{}}), "agentflow.schedule_add")
		if _, err := tool.Invoke(ctx, json.RawMessage(`{"workflow_ref":"   "}`)); err == nil || !strings.Contains(err.Error(), "workflow_ref is required") {
			t.Fatalf("expected workflow_ref error, got %v", err)
		}
		if _, err := tool.Invoke(ctx, json.RawMessage(`{"workflow_ref":"build"}`)); err == nil || !strings.Contains(err.Error(), "either cron or every is required") {
			t.Fatalf("expected cron/every error, got %v", err)
		}
	})

	t.Run("add_reports_resolution_build_and_store_errors", func(t *testing.T) {
		root := t.TempDir()
		absWorkflow := filepath.Join(root, "workflow.yaml")
		mustWriteFile(t, absWorkflow, "name: build\n")

		if _, err := findTool(t, BuildTools(&ToolEnvironment{Schedules: &fakeSchedules{}, ProjectPath: root}), "agentflow.schedule_add").Invoke(ctx, json.RawMessage(`{"workflow_ref":"missing","cron":"* * * * *"}`)); err == nil || !strings.Contains(err.Error(), "resolve workflow \"missing\"") {
			t.Fatalf("expected resolve workflow error, got %v", err)
		}

		// ResolveWorkingDir only errors when filepath.Abs fails, which is not
		// reliably reproducible in this sandbox.

		if _, err := findTool(t, BuildTools(&ToolEnvironment{Schedules: &fakeSchedules{}, ProjectPath: root}), "agentflow.schedule_add").Invoke(ctx, json.RawMessage(fmt.Sprintf(`{"workflow_ref":%q,"cron":"* * * * *","every":"15m"}`, absWorkflow))); err == nil || !strings.Contains(err.Error(), "cron and every are mutually exclusive") {
			t.Fatalf("expected mutually exclusive error, got %v", err)
		}

		registry := &fakeSchedules{addErr: errors.New("boom")}
		tool := findTool(t, BuildTools(&ToolEnvironment{Schedules: registry, ProjectPath: root}), "agentflow.schedule_add")
		_, err := tool.Invoke(ctx, json.RawMessage(fmt.Sprintf(`{"workflow_ref":%q,"every":"15m"}`, absWorkflow)))
		if err == nil || !strings.Contains(err.Error(), "add schedule: boom") {
			t.Fatalf("expected add error, got %v", err)
		}
	})

	t.Run("add_succeeds_with_absolute_workflow_path", func(t *testing.T) {
		root := t.TempDir()
		workflowPath := filepath.Join(root, "workflow.yaml")
		mustWriteFile(t, workflowPath, "name: nightly\n")
		registry := &fakeSchedules{}
		tool := findTool(t, BuildTools(&ToolEnvironment{Schedules: registry, ProjectPath: root}), "agentflow.schedule_add")
		result, err := tool.Invoke(ctx, json.RawMessage(fmt.Sprintf(`{"workflow_ref":%q,"every":"15m","tag":"nightly"}`, workflowPath)))
		if err != nil {
			t.Fatalf("invoke: %v", err)
		}
		if result.(scheduleAddOutput).Schedule.Tag != "nightly" {
			t.Fatalf("unexpected schedule output: %+v", result)
		}
	})

	t.Run("remove_requires_registry_and_id", func(t *testing.T) {
		if _, err := findTool(t, BuildTools(&ToolEnvironment{}), "agentflow.schedule_remove").Invoke(ctx, nil); err == nil || !strings.Contains(err.Error(), "schedule registry is not configured") {
			t.Fatalf("expected missing registry error, got %v", err)
		}
		tool := findTool(t, BuildTools(&ToolEnvironment{Schedules: &fakeSchedules{}}), "agentflow.schedule_remove")
		if _, err := tool.Invoke(ctx, json.RawMessage(`{"id":"   "}`)); err == nil || !strings.Contains(err.Error(), "id is required") {
			t.Fatalf("expected id error, got %v", err)
		}
	})

	t.Run("remove_wraps_get_and_remove_errors", func(t *testing.T) {
		registry := &fakeSchedules{getErr: errors.New("missing")}
		tool := findTool(t, BuildTools(&ToolEnvironment{Schedules: registry}), "agentflow.schedule_remove")
		if _, err := tool.Invoke(ctx, json.RawMessage(`{"id":"s1"}`)); err == nil || !strings.Contains(err.Error(), "get schedule s1: missing") {
			t.Fatalf("expected get error, got %v", err)
		}

		registry = &fakeSchedules{schedules: []app.Schedule{{ID: "s1"}}, removeErr: errors.New("boom")}
		tool = findTool(t, BuildTools(&ToolEnvironment{Schedules: registry}), "agentflow.schedule_remove")
		if _, err := tool.Invoke(ctx, json.RawMessage(`{"id":"s1"}`)); err == nil || !strings.Contains(err.Error(), "remove schedule s1: boom") {
			t.Fatalf("expected remove error, got %v", err)
		}
	})

	t.Run("tick_requires_registry_and_wraps_dispatch_errors", func(t *testing.T) {
		if _, err := findTool(t, BuildTools(&ToolEnvironment{}), "agentflow.schedule_tick").Invoke(ctx, nil); err == nil || !strings.Contains(err.Error(), "schedule registry is not configured") {
			t.Fatalf("expected missing registry error, got %v", err)
		}

		registry := &fakeSchedules{listErr: errors.New("boom")}
		tool := findTool(t, BuildTools(&ToolEnvironment{Schedules: registry}), "agentflow.schedule_tick")
		if _, err := tool.Invoke(ctx, nil); err == nil || !strings.Contains(err.Error(), "boom") {
			t.Fatalf("expected wrapped tick error, got %v", err)
		}

		registry = &fakeSchedules{schedules: []app.Schedule{{ID: "s1", Enabled: true, ScheduleType: "cron", Cron: "* * * * *"}}}
		oldFactory := newScheduleDispatcher
		newScheduleDispatcher = func() scheduleDispatcher { return &fakeScheduleDispatcher{err: errors.New("dispatch boom")} }
		t.Cleanup(func() { newScheduleDispatcher = oldFactory })
		tool = findTool(t, BuildTools(&ToolEnvironment{Schedules: registry}), "agentflow.schedule_tick")
		if _, err := tool.Invoke(ctx, nil); err == nil || !strings.Contains(err.Error(), "dispatch boom") {
			t.Fatalf("expected dispatcher error, got %v", err)
		}
	})
}

func TestShouldDispatchThroughExecScheduleDispatcher(t *testing.T) {
	dir := t.TempDir()
	binaryPath := filepath.Join(dir, "agentflow-dispatcher")
	mustWriteFile(t, binaryPath, "#!/bin/sh\nexit 0\n")
	if err := os.Chmod(binaryPath, 0o755); err != nil {
		t.Fatalf("chmod dispatcher: %v", err)
	}
	t.Setenv("AGENTFLOW_PATH", binaryPath)
	dispatcher := &execScheduleDispatcher{}
	schedule := app.Schedule{
		WorkflowRef:  "workflow.yaml",
		ScheduleType: "cron",
		Cron:         "* * * * *",
	}
	if err := dispatcher.Dispatch(context.Background(), schedule); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
}

func TestShouldReportWorkflowStatusBranching(t *testing.T) {
	ctx := context.Background()

	t.Run("missing_registry_and_run_id", func(t *testing.T) {
		tool := findTool(t, BuildTools(&ToolEnvironment{}), "agentflow.workflow_status")
		if _, err := tool.Invoke(ctx, nil); err == nil || !strings.Contains(err.Error(), "workflow run client is not configured") {
			t.Fatalf("expected missing client error, got %v", err)
		}

		tool = findTool(t, BuildTools(&ToolEnvironment{Runs: &fakeRuns{}}), "agentflow.workflow_status")
		if _, err := tool.Invoke(ctx, json.RawMessage(`{"run_id":"   "}`)); err == nil || !strings.Contains(err.Error(), "run_id is required") {
			t.Fatalf("expected run_id error, got %v", err)
		}
	})

	t.Run("wraps_backend_errors_and_returns_status", func(t *testing.T) {
		runs := &fakeRuns{statusErr: errors.New("boom")}
		tool := findTool(t, BuildTools(&ToolEnvironment{Runs: runs}), "agentflow.workflow_status")
		if _, err := tool.Invoke(ctx, json.RawMessage(`{"run_id":"r1"}`)); err == nil || !strings.Contains(err.Error(), "workflow status r1: boom") {
			t.Fatalf("expected backend error, got %v", err)
		}

		runs = &fakeRuns{runResp: daemon.RunWorkflowResponse{Run: daemon.WorkflowRun{ID: "r1", Status: "running"}}}
		tool = findTool(t, BuildTools(&ToolEnvironment{Runs: runs}), "agentflow.workflow_status")
		result, err := tool.Invoke(ctx, json.RawMessage(`{"run_id":"r1"}`))
		if err != nil {
			t.Fatalf("invoke: %v", err)
		}
		if result.(workflowStatusOutput).Run.Status != "running" {
			t.Fatalf("unexpected status output: %+v", result)
		}
	})

	t.Run("decode_error_is_returned", func(t *testing.T) {
		tool := findTool(t, BuildTools(&ToolEnvironment{Runs: &fakeRuns{}}), "agentflow.workflow_status")
		if _, err := tool.Invoke(ctx, json.RawMessage(`{"run_id":"r1","extra":true}`)); err == nil || !strings.Contains(err.Error(), "decode tool input") {
			t.Fatalf("expected decode error, got %v", err)
		}
	})
}

func mustWriteFile(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
