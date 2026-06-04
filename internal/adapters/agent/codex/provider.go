package codex

import (
	"context"
	"os"
	"strings"

	codexsdk "github.com/diasYuri/go-codex-sdk"

	"github.com/diasYuri/agentflow/internal/core/ports"
)

type Provider struct {
	codexPath string
}

func New(codexPath string) *Provider {
	return &Provider{codexPath: codexPath}
}

func (p *Provider) Run(ctx context.Context, req ports.AgentRequest) (ports.AgentResult, error) {
	res, _, err := p.RunWithHandle(ctx, req)
	return res, err
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func normalizeSandboxMode(value string) codexsdk.SandboxMode {
	switch strings.TrimSpace(value) {
	case "":
		return ""
	case string(codexsdk.SandboxModeReadOnly):
		return codexsdk.SandboxModeReadOnly
	case string(codexsdk.SandboxModeWorkspaceWrite), "seatbelt":
		return codexsdk.SandboxModeWorkspaceWrite
	case string(codexsdk.SandboxModeDangerFullAccess):
		return codexsdk.SandboxModeDangerFullAccess
	default:
		return ""
	}
}

func mergeCodexEnv(overrides map[string]string) map[string]string {
	env := make(map[string]string)
	for _, item := range os.Environ() {
		key, value, ok := strings.Cut(item, "=")
		if ok {
			env[key] = value
		}
	}
	for key, value := range overrides {
		env[key] = value
	}
	return env
}
