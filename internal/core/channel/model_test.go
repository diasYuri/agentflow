package channel

import (
	"testing"

	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

func TestIdentityMappingAllowsOnlyMappedScopeAndAction(t *testing.T) {
	mapping := IdentityMapping{ID: "m1", Channel: "slack", ExternalWorkspaceID: "T1", ExternalUserID: "U1", Actor: coremaestro.Actor{ID: "a1", Kind: coremaestro.ActorUser}, WorkspaceID: coreworkspace.DefaultWorkspaceID, ProjectIDs: []coreworkspace.ProjectID{"legacy-0123456789abcdef"}, Actions: []string{"objective.create"}}
	if !mapping.Allows(coreworkspace.Context{WorkspaceID: coreworkspace.DefaultWorkspaceID, ProjectID: "legacy-0123456789abcdef"}, "objective.create") {
		t.Fatal("expected mapped action to be allowed")
	}
	if mapping.Allows(coreworkspace.Context{WorkspaceID: coreworkspace.DefaultWorkspaceID, ProjectID: "legacy-fedcba9876543210"}, "objective.create") {
		t.Fatal("unexpected project access")
	}
	if mapping.Allows(coreworkspace.Context{WorkspaceID: coreworkspace.DefaultWorkspaceID, ProjectID: "legacy-0123456789abcdef"}, "objective.cancel") {
		t.Fatal("unexpected action access")
	}
}
