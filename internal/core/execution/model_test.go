package execution

import (
	"testing"

	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

func TestExecutionRejectsSecretLikeEnvironmentMaterialOnlyByReference(t *testing.T) {
	value := Execution{
		ID:          "execution-1",
		Workspace:   coreworkspace.Context{},
		TargetKind:  TargetAgent,
		TaskID:      "task-1",
		Status:      StatusQueued,
		Environment: ExecutionEnvironment{WorkingDir: "/tmp/task", CredentialRef: "secret://workspace/token"},
	}
	if err := value.Validate(); err != nil {
		t.Fatalf("reference-only environment should validate: %v", err)
	}
	value.Environment.WorkingDir = ""
	if err := value.Validate(); err == nil {
		t.Fatal("expected missing working directory to fail")
	}
}
