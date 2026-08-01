package workspace

import "testing"

func TestNormalizeWorkspace(t *testing.T) {
	got, err := NormalizeWorkspace(Workspace{ID: " 4ad5e6ac-9b1c-46fc-971c-ad17abdc7d73 ", Name: " Team "})
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "4ad5e6ac-9b1c-46fc-971c-ad17abdc7d73" || got.Name != "Team" {
		t.Fatalf("unexpected workspace: %#v", got)
	}
}

func TestNormalizeProject(t *testing.T) {
	got, err := NormalizeProject(Project{
		ID:          "a154fa55-d68f-44f9-9497-c3111640a18f",
		WorkspaceID: "4ad5e6ac-9b1c-46fc-971c-ad17abdc7d73",
		Name:        "demo",
		Path:        "/tmp/demo",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Repository.Root != got.Path || got.Repository.VCS != "git" {
		t.Fatalf("unexpected project: %#v", got)
	}
}

func TestNormalizeWorkspaceRejectsMutableIdentifier(t *testing.T) {
	if _, err := NormalizeWorkspace(Workspace{ID: "team", Name: "Team"}); err == nil {
		t.Fatal("expected non-UUID workspace id to be rejected")
	}
}

func TestContextDefaultsToLegacyWorkspace(t *testing.T) {
	if got := (Context{}).Normalize(); got.WorkspaceID != DefaultWorkspaceID {
		t.Fatalf("unexpected context: %#v", got)
	}
}

func TestContextValidateRejectsInvalidWorkspaceID(t *testing.T) {
	err := (Context{WorkspaceID: "team"}).Validate()
	if err == nil || err.Error() != `workspace id "team" must be a UUID` {
		t.Fatalf("expected invalid workspace error, got %v", err)
	}
}

func TestContextValidateAcceptsLegacyDefault(t *testing.T) {
	if err := (Context{}).Validate(); err != nil {
		t.Fatalf("expected default workspace to be valid: %v", err)
	}
}
