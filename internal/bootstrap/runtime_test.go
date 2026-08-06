package bootstrap

import "testing"

func TestNewRunWorkflowUseCaseRegistersAgentProviders(t *testing.T) {
	uc, err := NewRunWorkflowUseCase(RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}

	for provider, wantResume := range map[string]bool{"codex": true, "claude": true, "pi": false, "opencode": true} {
		if !uc.Agents.HasProvider(provider) {
			t.Fatalf("expected provider %q to be registered", provider)
		}
		v2, ok := uc.AgentV2.GetV2(provider)
		if !ok {
			t.Fatalf("expected v2 provider %q to be registered", provider)
		}
		resumer, ok := v2.(interface{ CanResumeV2() bool })
		if !ok || resumer.CanResumeV2() != wantResume {
			t.Fatalf("provider %q resume capability = %#v, want %t", provider, resumer, wantResume)
		}
	}
	if !uc.Worktrees.HasProvider("git") {
		t.Fatal("expected git worktree executor to be registered")
	}
}
