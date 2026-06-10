package schedules

import (
	"github.com/diasYuri/agentflow/internal/workflowctl/paths"
	"testing"
)

func TestFindAgentflowBinaryRespectsEnvVar(t *testing.T) {
	t.Setenv("AGENTFLOW_PATH", "/custom/agentflow")
	got, err := paths.FindBinary("agentflow", "AGENTFLOW_PATH")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "/custom/agentflow" {
		t.Errorf("FindAgentflowBinary() = %q, want /custom/agentflow", got)
	}
}

func TestFindAgentflowBinaryReturnsErrorWhenNotFound(t *testing.T) {
	t.Setenv("AGENTFLOW_PATH", "")
	// Remove agentflow from PATH to force failure
	t.Setenv("PATH", "")
	_, err := paths.FindBinary("agentflow-missing", "AGENTFLOW_PATH")
	if err == nil {
		t.Error("expected error when binary not found")
	}
}
