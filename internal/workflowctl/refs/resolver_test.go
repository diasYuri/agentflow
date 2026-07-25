package refs

import (
	"errors"
	"testing"

	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type fakeProjectResolver struct {
	project coreworkspace.Project
	err     error
}

func (f *fakeProjectResolver) Resolve(name string) (coreworkspace.Project, error) {
	return f.project, f.err
}

func TestResolve_should_return_ref_unchanged_when_no_project(t *testing.T) {
	r := NewResolver(&fakeProjectResolver{})
	got, err := r.Resolve("build.yaml", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "build.yaml" {
		t.Fatalf("expected build.yaml, got %q", got)
	}
}

func TestResolve_should_return_ref_unchanged_when_ref_is_path(t *testing.T) {
	r := NewResolver(&fakeProjectResolver{})
	got, err := r.Resolve("./workflows/build.yaml", "my-project")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "./workflows/build.yaml" {
		t.Fatalf("expected ./workflows/build.yaml, got %q", got)
	}
}

func TestResolve_should_return_project_error_when_project_lookup_fails(t *testing.T) {
	resolver := &fakeProjectResolver{
		err: errors.New("project not found"),
	}
	r := NewResolver(resolver)
	_, err := r.Resolve("build", "missing")
	if err == nil {
		t.Fatal("expected error")
	}
	if err.Error() != "project not found" {
		t.Fatalf("unexpected error message: %v", err)
	}
}

func TestResolve_should_trim_project_name(t *testing.T) {
	r := NewResolver(&fakeProjectResolver{})
	got, err := r.Resolve("build.yaml", "   ")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "build.yaml" {
		t.Fatalf("expected build.yaml, got %q", got)
	}
}
