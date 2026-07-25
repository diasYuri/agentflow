package bootstrap

import "testing"

func TestNewRunWorkflowUseCaseRegistersAgentProviders(t *testing.T) {
	uc, err := NewRunWorkflowUseCase(RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}

	for _, provider := range []string{"codex", "claude", "pi", "opencode"} {
		if !uc.Agents.HasProvider(provider) {
			t.Fatalf("expected provider %q to be registered", provider)
		}
	}
	if !uc.Worktrees.HasProvider("git") {
		t.Fatal("expected git worktree executor to be registered")
	}
}
