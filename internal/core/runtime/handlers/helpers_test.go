package handlers

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	corerun "github.com/diasYuri/agentflow/internal/core/run"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

func TestShouldResolveInputsAndApplyWorkflowOverrides(t *testing.T) {
	spec := coreworkflow.WorkflowSpec{
		Inputs: map[string]coreworkflow.InputSpec{
			"required":     {Required: true},
			"with-default": {Default: "fallback"},
		},
		Vars: map[string]any{"existing": "keep"},
	}
	resolved, err := ResolveInputs(spec, map[string]any{"required": "value", "extra": 42})
	if err != nil {
		t.Fatal(err)
	}
	if resolved["required"] != "value" || resolved["with-default"] != "fallback" || resolved["extra"] != 42 {
		t.Fatalf("unexpected resolved inputs: %#v", resolved)
	}
	if _, err := ResolveInputs(spec, map[string]any{}); err == nil {
		t.Fatal("expected required input error")
	}

	ApplyWorkflowOverrides(&spec, Options{Vars: map[string]any{"existing": "updated", "new": "value"}, MaxConcurrency: 3})
	if spec.Vars["existing"] != "updated" || spec.Vars["new"] != "value" || spec.Execution.MaxConcurrency != 3 {
		t.Fatalf("unexpected workflow overrides: %#v", spec)
	}

	var nilVars coreworkflow.WorkflowSpec
	mergeVars(&nilVars, map[string]any{"key": "value"})
	if nilVars.Vars["key"] != "value" {
		t.Fatalf("expected mergeVars to initialize vars, got %#v", nilVars.Vars)
	}
}

func TestShouldLoadSecretsAndHandleMissingRequiredValues(t *testing.T) {
	t.Setenv("HANDLERS_SECRET", "secret-value")
	secrets, err := loadSecrets(coreworkflow.WorkflowSpec{Secrets: map[string]coreworkflow.SecretSpec{
		"present":  {Env: "HANDLERS_SECRET", Required: true},
		"optional": {Env: "HANDLERS_OPTIONAL", Required: false},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if secrets["present"] != "secret-value" {
		t.Fatalf("unexpected loaded secrets: %#v", secrets)
	}
	if _, err := loadSecrets(coreworkflow.WorkflowSpec{Secrets: map[string]coreworkflow.SecretSpec{"missing": {Required: true}}}); err == nil {
		t.Fatal("expected missing env error")
	}
	if _, err := loadSecrets(coreworkflow.WorkflowSpec{Secrets: map[string]coreworkflow.SecretSpec{"missing": {Env: "HANDLERS_OPTIONAL", Required: true}}}); err == nil {
		t.Fatal("expected required env error")
	}
}

func TestShouldEvaluateWorkflowHelpers(t *testing.T) {
	if effectiveRetries(coreworkflow.WorkflowSpec{Defaults: coreworkflow.DefaultsSpec{Retries: 2}}, coreworkflow.NodeSpec{}) != 2 {
		t.Fatal("expected default retries")
	}
	if effectiveRetries(coreworkflow.WorkflowSpec{Defaults: coreworkflow.DefaultsSpec{Retries: 2}}, coreworkflow.NodeSpec{Retries: 1}) != 1 {
		t.Fatal("expected node retries")
	}
	if effectiveTimeout(coreworkflow.WorkflowSpec{Defaults: coreworkflow.DefaultsSpec{Timeout: 7}}, coreworkflow.NodeSpec{}) != 7 {
		t.Fatal("expected default timeout")
	}
	if effectiveWorkingDir(coreworkflow.WorkflowSpec{Defaults: coreworkflow.DefaultsSpec{WorkingDir: "work"}}, coreworkflow.NodeSpec{}) != "work" {
		t.Fatal("expected default working dir")
	}
	if effectiveWorkingDir(coreworkflow.WorkflowSpec{}, coreworkflow.NodeSpec{}) != "." {
		t.Fatal("expected dot working dir")
	}
	if resolvePath("/base", "child") != "/base/child" {
		t.Fatal("expected joined path")
	}
	if effectiveShell(coreworkflow.NodeSpec{}) != "bash" || effectiveShell(coreworkflow.NodeSpec{Shell: "zsh"}) != "zsh" {
		t.Fatal("unexpected shell resolution")
	}
	if effectiveAgentSandbox(coreworkflow.NodeSpec{Sandbox: coreworkflow.SandboxSpec{Mode: "custom"}}).Mode != "custom" {
		t.Fatal("expected explicit sandbox")
	}
	write := true
	if effectiveAgentSandbox(coreworkflow.NodeSpec{Permission: &coreworkflow.PermissionSpec{Write: &write}}).Mode != "workspace-write" {
		t.Fatal("expected workspace-write sandbox")
	}
	read := false
	if effectiveAgentSandbox(coreworkflow.NodeSpec{Permission: &coreworkflow.PermissionSpec{Write: &read}}).Mode != "read-only" {
		t.Fatal("expected read-only sandbox")
	}
	if maxOutputBytes(coreworkflow.WorkflowSpec{}) != 1024*1024 {
		t.Fatal("expected default max output bytes")
	}
	if maxOutputBytes(coreworkflow.WorkflowSpec{Execution: coreworkflow.ExecutionSpec{MaxNodeOutputBytes: 10}}) != 10 {
		t.Fatal("expected workflow max output bytes")
	}
	if !isFailure(corerun.NodeFailed) || !isFailure(corerun.NodeTimeout) || !isFailure(corerun.NodeCancelled) || isFailure(corerun.NodeSuccess) {
		t.Fatal("unexpected failure classification")
	}
	if eventForResult("ok", "fail", corerun.NodeSuccess) != "ok" || eventForResult("ok", "fail", corerun.NodeFailed) != "fail" {
		t.Fatal("unexpected event selection")
	}
}

func TestShouldSortAndFormatHelperValues(t *testing.T) {
	results := map[string]corerun.NodeResult{
		"b": {Status: corerun.NodeFailed, Error: "b-failed"},
		"a": {Status: corerun.NodeFailed, Error: "a-failed"},
	}
	if got := firstFailureReason(results); got != "a-failed" {
		t.Fatalf("expected sorted first failure, got %q", got)
	}
	ids := sortedNodeIDs(map[string]corerun.NodeResult{"b": {}, "a": {}})
	if !reflect.DeepEqual(ids, []string{"a", "b"}) {
		t.Fatalf("unexpected node order: %#v", ids)
	}
	if sanitizeName("  Hello World  ") != "hello-world" {
		t.Fatal("unexpected sanitized name")
	}
	if exprSafeKey(" Hello-World! ") != "hello_world" {
		t.Fatal("unexpected expression-safe key")
	}
	if JSONString(map[string]any{"a": 1}) == "" {
		t.Fatal("expected json string")
	}
	if got := appendPath([]string{"root"}, "child", "leaf"); !reflect.DeepEqual(got, []string{"root", "child", "leaf"}) {
		t.Fatalf("unexpected path: %#v", got)
	}
	if resultValue(corerun.NodeResult{Output: "value"}) != "value" {
		t.Fatal("expected output value")
	}
	if got := resultValue(corerun.NodeResult{Outputs: []any{"one", "two"}}); !reflect.DeepEqual(got, []any{"one", "two"}) {
		t.Fatalf("unexpected outputs value: %#v", got)
	}
	if countFailedNodes(results) != 2 {
		t.Fatal("expected two failed nodes")
	}
	metrics := computeSlowestNodes(map[string]corerun.NodeMetrics{
		"b": {NodeID: "b", DurationMS: 1},
		"a": {NodeID: "a", DurationMS: 4},
	})
	if !reflect.DeepEqual(metrics, []corerun.SlowestNode{{NodeID: "a", DurationMS: 4}, {NodeID: "b", DurationMS: 1}}) {
		t.Fatalf("unexpected slowest nodes: %#v", metrics)
	}
	if maskError(corerun.NewSecretMasker(map[string]any{"secret": "top-secret"}), errors.New("top-secret leaked")).Error() != "[REDACTED] leaked" {
		t.Fatal("expected masked error")
	}
}

func TestShouldMaterializeDeclaredOutputsAndConvertMaps(t *testing.T) {
	if outputs, err := materializeDeclaredOutputs(coreworkflow.NodeSpec{ID: "node", Outputs: map[string]coreworkflow.NodeOutputSpec{"status": {Type: "string"}}}, "ok"); err != nil || outputs["status"] != "ok" {
		t.Fatalf("expected scalar single output materialization, got %#v %v", outputs, err)
	}
	outputs, err := materializeDeclaredOutputs(coreworkflow.NodeSpec{ID: "node", Outputs: map[string]coreworkflow.NodeOutputSpec{"status": {Type: "string"}}}, map[string]any{"status": "ok"})
	if err != nil {
		t.Fatal(err)
	}
	if outputs["status"] != "ok" {
		t.Fatalf("unexpected materialized outputs: %#v", outputs)
	}
	if _, err := materializeDeclaredOutputs(coreworkflow.NodeSpec{ID: "node", Outputs: map[string]coreworkflow.NodeOutputSpec{"status": {Type: "string"}}}, map[string]any{}); err == nil {
		t.Fatal("expected missing output error")
	}
	if _, err := materializeDeclaredOutputs(coreworkflow.NodeSpec{ID: "node", Outputs: map[string]coreworkflow.NodeOutputSpec{"status": {Type: "integer"}}}, map[string]any{"status": "ok"}); err == nil {
		t.Fatal("expected schema validation error")
	}
	if got, ok := toStringKeyMap(map[string]string{"a": "b"}); !ok || got["a"] != "b" {
		t.Fatalf("unexpected string map conversion: %#v %v", got, ok)
	}
	type sample struct{ Name string }
	if got, ok := toStringKeyMap(sample{Name: "value"}); !ok || got["Name"] != "value" {
		t.Fatalf("unexpected struct conversion: %#v %v", got, ok)
	}
	if _, ok := toStringKeyMap(42); ok {
		t.Fatal("expected unsupported value to fail")
	}
}

func TestShouldRejectDeclaredArtifactWhenSourceIsSymlink(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
	workingDir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(workingDir, "link.txt")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	state := newExecutionState("art-1", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "art"}}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())
	state.baseWorkingDir = workingDir
	ref := executor.copyDeclaredArtifact(context.Background(), state, coreworkflow.NodeSpec{ID: "node"}, corerun.NodeResult{}, workingDir, coreworkflow.ArtifactSpec{Name: "link", Path: "link.txt"})
	if ref.ID != "" {
		t.Fatalf("expected symlink artifact to be rejected, got %#v", ref)
	}
}

func TestShouldHandleForEachAndNodeStateHelpers(t *testing.T) {
	plan := coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "state-flow"}}
	state := newExecutionState("run-1", plan, map[string]any{"items": []any{"a"}}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), time.Now())
	if items, err := (&Executor{}).forEachItems(nil, state, coreworkflow.NodeSpec{}); err != nil || !reflect.DeepEqual(items, []any{nil}) {
		t.Fatalf("expected nil for-each item, got %#v %v", items, err)
	}
	if items, err := (&Executor{}).forEachItems(nil, state, coreworkflow.NodeSpec{ForEach: "${inputs.items}"}); err != nil || !reflect.DeepEqual(items, []any{"a"}) {
		t.Fatalf("unexpected for-each items: %#v %v", items, err)
	}
	if !state.failFast(coreworkflow.NodeSpec{}) {
		t.Fatal("expected default fail-fast")
	}
	ff := false
	if state.failFast(coreworkflow.NodeSpec{FailFast: &ff}) {
		t.Fatal("expected node-level fail-fast override")
	}
	child := state.spawn(coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "child"}}, []string{"root"})
	child.set("child-node", corerun.NodeResult{RunID: "run-1", NodeID: "child-node", Status: corerun.NodeSuccess})
	state.set("parent-node", corerun.NodeResult{RunID: "run-1", NodeID: "parent-node", Status: corerun.NodeSuccess})
	if !child.hasResult("parent-node") || !child.hasResult("child-node") {
		t.Fatal("expected parent and child results to be visible")
	}
	if got := child.mergedNodes(); len(got) != 2 {
		t.Fatalf("expected merged nodes from parent and child, got %#v", got)
	}
	if child.parent == nil || child.baseWorkingDir != state.baseWorkingDir {
		t.Fatal("expected spawned state to inherit parent context")
	}
	if child.evalContext(nil, nil, nil).Run["workflow"] != "child" {
		t.Fatal("expected child eval context")
	}
}

func TestShouldMapMediaTypesByExtension(t *testing.T) {
	cases := map[string]string{
		".json":  "application/json",
		".txt":   "text/plain",
		".md":    "text/markdown",
		".yaml":  "application/x-yaml",
		".html":  "text/html",
		".xml":   "application/xml",
		".csv":   "text/csv",
		".png":   "image/png",
		".jpg":   "image/jpeg",
		".gif":   "image/gif",
		".svg":   "image/svg+xml",
		".pdf":   "application/pdf",
		".zip":   "application/zip",
		".tar":   "application/x-tar",
		".gz":    "application/gzip",
		".js":    "application/javascript",
		".css":   "text/css",
		".other": "application/octet-stream",
	}
	for ext, expected := range cases {
		if got := mediaTypeByExt(ext); got != expected {
			t.Fatalf("mediaTypeByExt(%q) = %q, want %q", ext, got, expected)
		}
	}
	for _, mt := range []string{"text/plain", "application/json", "application/x-yaml", "application/javascript", "application/xml", "application/sql"} {
		if !isTextMediaType(mt) {
			t.Fatalf("expected %s to be text", mt)
		}
	}
	if isTextMediaType("image/png") {
		t.Fatal("expected image/png to be non-text")
	}
}
