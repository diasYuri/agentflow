package resource

import (
	"strings"
	"testing"

	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

const (
	workspaceID = coreworkspace.WorkspaceID("4ad5e6ac-9b1c-46fc-971c-ad17abdc7d73")
	projectID   = coreworkspace.ProjectID("a154fa55-d68f-44f9-9497-c3111640a18f")
)

func TestResourceValidateOwnership(t *testing.T) {
	tests := []struct {
		name string
		item Resource
		want string
	}{
		{name: "workspace definition", item: Resource{ID: "definition-1", Kind: KindWorkflowDefinition, Owner: Owner{WorkspaceID: workspaceID}}},
		{name: "project repository", item: Resource{ID: "repository-1", Kind: KindRepository, Owner: Owner{WorkspaceID: workspaceID, ProjectID: projectID}}},
		{name: "repository without project", item: Resource{ID: "repository-1", Kind: KindRepository, Owner: Owner{WorkspaceID: workspaceID}}, want: "cannot be workspace-scoped"},
		{name: "unknown kind", item: Resource{ID: "x", Kind: "unknown", Owner: Owner{WorkspaceID: workspaceID}}, want: "not supported"},
		{name: "missing id", item: Resource{Kind: KindRun, Owner: Owner{WorkspaceID: workspaceID}}, want: "id is required"},
		{name: "invalid name", item: Resource{ID: "x", Kind: KindRun, Name: "a/b", Owner: Owner{WorkspaceID: workspaceID}}, want: "cannot contain path separators"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.item.Validate()
			if tc.want == "" && err != nil {
				t.Fatal(err)
			}
			if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("Validate() error = %v, want %q", err, tc.want)
			}
		})
	}
}
