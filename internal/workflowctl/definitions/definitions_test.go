package definitions

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/diasYuri/agentflow/internal/core/workflow"
	"github.com/diasYuri/agentflow/internal/workflowctl/paths"
)

func TestList_should_return_empty_when_no_roots(t *testing.T) {
	ctx := context.Background()
	got, err := List(ctx, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected empty, got %d", len(got))
	}
}

func TestList_should_skip_nonexistent_roots(t *testing.T) {
	ctx := context.Background()
	roots := []paths.DefinitionRoot{{Path: "/does/not/exist", Source: "test"}}
	got, err := List(ctx, roots)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected empty, got %d", len(got))
	}
}

func TestList_should_find_workflow_definitions(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	wfDir := filepath.Join(dir, ".agentflow", "workflows")
	if err := os.MkdirAll(wfDir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := `name: test-workflow` + "\n" + `version: "1"` + "\n" + `description: A test workflow` + "\n" + `nodes:` + "\n" + `  - id: step1` + "\n" + `    kind: noop`
	if err := os.WriteFile(filepath.Join(wfDir, "test.yaml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	roots := []paths.DefinitionRoot{{Path: wfDir, Source: "test"}}
	got, err := List(ctx, roots)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("expected 1 definition, got %d", len(got))
	}
	if got[0].Name != "test-workflow" {
		t.Fatalf("expected name test-workflow, got %q", got[0].Name)
	}
	if got[0].Version != "1" {
		t.Fatalf("expected version 1, got %q", got[0].Version)
	}
	if got[0].NodeCount != 1 {
		t.Fatalf("expected 1 node, got %d", got[0].NodeCount)
	}
	if got[0].Source != "test" {
		t.Fatalf("expected source test, got %q", got[0].Source)
	}
}

func TestList_should_deduplicate_by_name(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	wfDir := filepath.Join(dir, "workflows")
	if err := os.MkdirAll(wfDir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := `name: dup` + "\n" + `version: "1"` + "\n" + `nodes:` + "\n" + `  - id: step1` + "\n" + `    kind: noop`
	if err := os.WriteFile(filepath.Join(wfDir, "a.yaml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "b.yaml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	roots := []paths.DefinitionRoot{{Path: wfDir, Source: "test"}}
	got, err := List(ctx, roots)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("expected 1 definition after dedup, got %d", len(got))
	}
}

func TestList_should_sort_by_name(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	wfDir := filepath.Join(dir, "workflows")
	if err := os.MkdirAll(wfDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"charlie", "alpha", "bravo"} {
		content := `name: ` + name + "\n" + `version: "1"` + "\n" + `nodes:` + "\n" + `  - id: step1` + "\n" + `    kind: noop`
		if err := os.WriteFile(filepath.Join(wfDir, name+".yaml"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	roots := []paths.DefinitionRoot{{Path: wfDir, Source: "test"}}
	got, err := List(ctx, roots)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("expected 3 definitions, got %d", len(got))
	}
	expected := []string{"alpha", "bravo", "charlie"}
	for i, want := range expected {
		if got[i].Name != want {
			t.Fatalf("expected %q at index %d, got %q", want, i, got[i].Name)
		}
	}
}

func TestList_should_skip_invalid_yaml(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	wfDir := filepath.Join(dir, "workflows")
	if err := os.MkdirAll(wfDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "bad.yaml"), []byte("notvalidyaml"), 0o644); err != nil {
		t.Fatal(err)
	}
	roots := []paths.DefinitionRoot{{Path: wfDir, Source: "test"}}
	got, err := List(ctx, roots)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected 0 definitions, got %d", len(got))
	}
}

func TestList_should_skip_workflows_without_name(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	wfDir := filepath.Join(dir, "workflows")
	if err := os.MkdirAll(wfDir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := `version: "1"` + "\n" + `nodes:` + "\n" + `  - id: step1` + "\n" + `    kind: noop`
	if err := os.WriteFile(filepath.Join(wfDir, "noname.yaml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	roots := []paths.DefinitionRoot{{Path: wfDir, Source: "test"}}
	got, err := List(ctx, roots)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected 0 definitions, got %d", len(got))
	}
}

func TestDescribe_should_return_not_found_for_empty_ref(t *testing.T) {
	ctx := context.Background()
	detail, ok, err := Describe(ctx, "", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ok {
		t.Fatal("expected not found for empty ref")
	}
	if detail.Name != "" {
		t.Fatalf("expected empty detail, got %+v", detail)
	}
}

func TestDescribe_should_find_workflow_by_name(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	wfDir := filepath.Join(dir, ".agentflow", "workflows")
	if err := os.MkdirAll(wfDir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := `name: my-wf` + "\n" + `version: "1"` + "\n" + `nodes:` + "\n" + `  - id: step1` + "\n" + `    kind: noop`
	if err := os.WriteFile(filepath.Join(wfDir, "my-wf.yaml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	detail, ok, err := Describe(ctx, "my-wf", []string{wfDir})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !ok {
		t.Fatal("expected to find workflow")
	}
	if detail.Name != "my-wf" {
		t.Fatalf("expected name my-wf, got %q", detail.Name)
	}
	if detail.Graph == "" {
		t.Fatal("expected graph to be generated")
	}
}

func TestDescribe_should_return_not_found_for_missing_workflow(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	wfDir := filepath.Join(dir, ".agentflow", "workflows")
	if err := os.MkdirAll(wfDir, 0o755); err != nil {
		t.Fatal(err)
	}
	detail, ok, err := Describe(ctx, "missing", []string{wfDir})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ok {
		t.Fatal("expected not found")
	}
	if detail.Name != "" {
		t.Fatalf("expected empty detail, got %+v", detail)
	}
}

func TestRequiredInputs_should_return_required_names(t *testing.T) {
	inputs := map[string]workflow.InputSpec{
		"opt":  {Required: false},
		"req1": {Required: true},
		"req2": {Required: true},
	}
	got := RequiredInputs(inputs)
	expected := []string{"req1", "req2"}
	if len(got) != len(expected) {
		t.Fatalf("expected %v, got %v", expected, got)
	}
	for i, want := range expected {
		if got[i] != want {
			t.Fatalf("expected %q at index %d, got %q", want, i, got[i])
		}
	}
}

func TestRequiredInputs_should_return_nil_when_empty(t *testing.T) {
	got := RequiredInputs(nil)
	if got != nil {
		t.Fatalf("expected nil, got %v", got)
	}
}

func TestIsMissingWorkflowDefinitionError_should_match_not_found(t *testing.T) {
	if !IsMissingWorkflowDefinitionError(fmt.Errorf("workflow not found")) {
		t.Error("expected true for not found error")
	}
}

func TestIsMissingWorkflowDefinitionError_should_match_does_not_exist(t *testing.T) {
	if !IsMissingWorkflowDefinitionError(fmt.Errorf("file does not exist")) {
		t.Error("expected true for does not exist error")
	}
}

func TestIsMissingWorkflowDefinitionError_should_match_os_notexist(t *testing.T) {
	if !IsMissingWorkflowDefinitionError(os.ErrNotExist) {
		t.Error("expected true for os.ErrNotExist")
	}
}

func TestIsMissingWorkflowDefinitionError_should_return_false_for_nil(t *testing.T) {
	if IsMissingWorkflowDefinitionError(nil) {
		t.Error("expected false for nil error")
	}
}
