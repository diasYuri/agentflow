package paths

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIsWorkflowPath_yamlExtensionWithSeparator(t *testing.T) {
	if !IsWorkflowPath("workflows/build.yaml") {
		t.Error("expected path with separator to be a workflow path")
	}
}

func TestIsWorkflowPath_ymlExtensionAbsolute(t *testing.T) {
	if !IsWorkflowPath("/abs/path/to/workflow.yml") {
		t.Error("expected absolute path to be a workflow path")
	}
}

func TestIsWorkflowPath_jsonExtensionAbsolute(t *testing.T) {
	if !IsWorkflowPath("/abs/path/to/workflow.json") {
		t.Error("expected absolute json path to be a workflow path")
	}
}

func TestIsWorkflowPath_existingFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.yaml")
	if err := os.WriteFile(path, []byte("test"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !IsWorkflowPath(path) {
		t.Error("expected existing file to be a workflow path")
	}
}

func TestIsWorkflowPath_nonWorkflowExtension(t *testing.T) {
	if IsWorkflowPath("readme.md") {
		t.Error("expected .md file not to be a workflow path")
	}
}

func TestIsWorkflowPath_plainName(t *testing.T) {
	if IsWorkflowPath("build") {
		t.Error("expected plain name without ext not to be a workflow path")
	}
}

func TestIsWorkflowPath_empty(t *testing.T) {
	if IsWorkflowPath("") {
		t.Error("expected empty string not to be a workflow path")
	}
}

func TestIsWorkflowDefinitionFile_yaml(t *testing.T) {
	if !IsWorkflowDefinitionFile("build.yaml") {
		t.Error("expected .yaml to be a workflow definition file")
	}
}

func TestIsWorkflowDefinitionFile_yml(t *testing.T) {
	if !IsWorkflowDefinitionFile("build.yml") {
		t.Error("expected .yml to be a workflow definition file")
	}
}

func TestIsWorkflowDefinitionFile_json(t *testing.T) {
	if IsWorkflowDefinitionFile("build.json") {
		t.Error("expected .json not to be a workflow definition file")
	}
}

func TestIsWorkflowDefinitionFile_other(t *testing.T) {
	if IsWorkflowDefinitionFile("readme.md") {
		t.Error("expected .md not to be a workflow definition file")
	}
}

func TestIsWorkflowDefinitionFile_caseInsensitive(t *testing.T) {
	if !IsWorkflowDefinitionFile("build.YAML") {
		t.Error("expected uppercase .YAML to be a workflow definition file")
	}
}

func TestResolveAbsolute_empty(t *testing.T) {
	got, err := ResolveAbsolute("")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "" {
		t.Fatalf("expected empty, got %q", got)
	}
}

func TestResolveAbsolute_alreadyAbsolute(t *testing.T) {
	got, err := ResolveAbsolute("/tmp/test")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "/tmp/test" {
		t.Fatalf("expected /tmp/test, got %q", got)
	}
}

func TestResolveAbsolute_relative(t *testing.T) {
	dir := t.TempDir()
	oldwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldwd) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PWD", dir)
	got, err := ResolveAbsolute("sub")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := filepath.Join(dir, "sub")
	if got != want {
		t.Fatalf("expected %q, got %q", want, got)
	}
}

func TestResolveWorkflowRef_emptyRef(t *testing.T) {
	_, err := ResolveWorkflowRef("/project", "")
	if err == nil {
		t.Error("expected error for empty ref")
	}
}

func TestResolveWorkflowRef_pathRef(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "build.yaml")
	if err := os.WriteFile(path, []byte("test"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := ResolveWorkflowRef("/project", path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != path {
		t.Fatalf("expected %q, got %q", path, got)
	}
}

func TestResolveWorkflowRef_withExtension(t *testing.T) {
	dir := t.TempDir()
	workflowDir := filepath.Join(dir, ".agentflow", "workflows")
	if err := os.MkdirAll(workflowDir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(workflowDir, "build.yaml")
	if err := os.WriteFile(path, []byte("test"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := ResolveWorkflowRef(dir, "build.yaml")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != path {
		t.Fatalf("expected %q, got %q", path, got)
	}
}

func TestResolveWorkflowRef_withoutExtension(t *testing.T) {
	dir := t.TempDir()
	workflowDir := filepath.Join(dir, ".agentflow", "workflows")
	if err := os.MkdirAll(workflowDir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(workflowDir, "deploy.yml")
	if err := os.WriteFile(path, []byte("test"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := ResolveWorkflowRef(dir, "deploy")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != path {
		t.Fatalf("expected %q, got %q", path, got)
	}
}

func TestResolveWorkflowRef_notFound(t *testing.T) {
	_, err := ResolveWorkflowRef("/nonexistent", "missing")
	if err == nil {
		t.Error("expected error when workflow not found")
	}
}

func TestDefinitionRoots_withProjectPath(t *testing.T) {
	roots := DefinitionRoots("/project", "", "")
	if len(roots) != 1 {
		t.Fatalf("expected 1 root, got %d", len(roots))
	}
	if roots[0].Source != "project" {
		t.Fatalf("expected source 'project', got %q", roots[0].Source)
	}
}

func TestDefinitionRoots_withLocalAndGlobal(t *testing.T) {
	dir := t.TempDir()
	home := t.TempDir()
	roots := DefinitionRoots("", dir, home)
	if len(roots) != 2 {
		t.Fatalf("expected 2 roots, got %d", len(roots))
	}
	if roots[0].Source != "local" {
		t.Fatalf("expected first source 'local', got %q", roots[0].Source)
	}
	if roots[1].Source != "global" {
		t.Fatalf("expected second source 'global', got %q", roots[1].Source)
	}
}

func TestDefinitionRoots_includesSamplesWhenPresent(t *testing.T) {
	dir := t.TempDir()
	samplesDir := filepath.Join(dir, "samples", "workflows")
	if err := os.MkdirAll(samplesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	roots := DefinitionRoots("", dir, "")
	foundSamples := false
	for _, root := range roots {
		if root.Source == "samples" {
			foundSamples = true
			break
		}
	}
	if !foundSamples {
		t.Error("expected samples root when samples/workflows exists")
	}
}

func TestProjectDefinitionRoots(t *testing.T) {
	dir := t.TempDir()
	roots := ProjectDefinitionRoots(dir)
	if len(roots) != 1 {
		t.Fatalf("expected 1 root, got %d", len(roots))
	}
	if roots[0].Source != "project" {
		t.Fatalf("expected source 'project', got %q", roots[0].Source)
	}
}

func TestProjectDefinitionRoots_includesSamples(t *testing.T) {
	dir := t.TempDir()
	samplesDir := filepath.Join(dir, "samples", "workflows")
	if err := os.MkdirAll(samplesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	roots := ProjectDefinitionRoots(dir)
	if len(roots) != 2 {
		t.Fatalf("expected 2 roots, got %d", len(roots))
	}
	if roots[1].Source != "samples" {
		t.Fatalf("expected second source 'samples', got %q", roots[1].Source)
	}
}
