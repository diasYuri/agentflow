package yaml

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultWorkflowRootsUsesWorkingDirectoryAndHomeDirectory(t *testing.T) {
	root := t.TempDir()
	cwd := filepath.Join(root, "cwd")
	home := filepath.Join(root, "home")
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}

	originalWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chdir(originalWD)
	})

	if err := os.Chdir(cwd); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)

	localRoot, globalRoot := defaultWorkflowRoots()

	actualWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	actualHome, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}

	wantLocal := filepath.Clean(filepath.Join(actualWD, ".agentflow", "workflows"))
	wantGlobal := filepath.Clean(filepath.Join(actualHome, ".agentflow", "workflows"))
	if localRoot != wantLocal {
		t.Fatalf("expected local root %q, got %q", wantLocal, localRoot)
	}
	if globalRoot != wantGlobal {
		t.Fatalf("expected global root %q, got %q", wantGlobal, globalRoot)
	}
}

func TestNewWorkflowRepositoryIgnoresBlankRootOverrides(t *testing.T) {
	root := t.TempDir()
	cwd := filepath.Join(root, "cwd")
	home := filepath.Join(root, "home")
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}

	originalWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chdir(originalWD)
	})

	if err := os.Chdir(cwd); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)

	repo := NewWorkflowRepository("   ", "\t")

	actualWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	actualHome, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}

	wantLocal := filepath.Clean(filepath.Join(actualWD, ".agentflow", "workflows"))
	wantGlobal := filepath.Clean(filepath.Join(actualHome, ".agentflow", "workflows"))
	if repo.localRoot != wantLocal {
		t.Fatalf("expected default local root %q, got %q", wantLocal, repo.localRoot)
	}
	if repo.globalRoot != wantGlobal {
		t.Fatalf("expected default global root %q, got %q", wantGlobal, repo.globalRoot)
	}
}
