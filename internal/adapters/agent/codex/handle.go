package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	codexsdk "github.com/diasYuri/go-codex-sdk"

	"github.com/diasYuri/agentflow/internal/core/ports"
)

// bestEffortHandle is the codex adapter's best-effort liveness handle.
// The codex SDK manages its own subprocess internally and does not
// expose the PID, so we conservatively report Alive() = (true, nil)
// until the SDK call returns. The runtime watchdog and supervisor
// treat the codex handle as opaque, which is the documented "no
// kill" path: we never know the PID, so we never kill.
type bestEffortHandle struct {
	startedAt  time.Time
	doneFlag   atomic.Bool
	mu         sync.Mutex
	stderrTail string
}

func (h *bestEffortHandle) PID() int             { return 0 }
func (h *bestEffortHandle) StartedAt() time.Time { return h.startedAt }

func (h *bestEffortHandle) Alive() error {
	if h.doneFlag.Load() {
		return fmt.Errorf("codex: call finished")
	}
	return nil
}

func (h *bestEffortHandle) markDone() {
	h.doneFlag.Store(true)
}

func (h *bestEffortHandle) setStderrTail(s string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stderrTail = s
}

func (h *bestEffortHandle) Stderr() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stderrTail
}

func (p *Provider) RunWithHandle(ctx context.Context, req ports.AgentRequest) (ports.AgentResult, ports.ProviderHandle, error) {
	if strings.TrimSpace(req.Prompt) == "" {
		return ports.AgentResult{}, nil, ports.NewProviderError(ports.ProviderErrorValidationFailed, "codex", fmt.Errorf("prompt is required"))
	}
	client, err := codexsdk.New(&codexsdk.CodexOptions{
		CodexPathOverride: firstNonEmpty(p.codexPath, os.Getenv("CODEX_PATH")),
		APIKey:            os.Getenv("OPENAI_API_KEY"),
		Env:               mergeCodexEnv(req.Env),
	})
	if err != nil {
		return ports.AgentResult{}, nil, ports.NewProviderError(ports.ProviderErrorProcessSpawnFailed, "codex", err)
	}
	thread := client.StartThread(&codexsdk.ThreadOptions{
		Model:            firstNonEmpty(req.Model, os.Getenv("CODEX_MODEL")),
		SandboxMode:      normalizeSandboxMode(firstNonEmpty(req.Sandbox.Mode, os.Getenv("CODEX_SANDBOX"))),
		ApprovalPolicy:   codexsdk.ApprovalModeNever,
		WorkingDirectory: req.WorkingDir,
		SkipGitRepoCheck: true,
	})
	prompt := req.Prompt
	if strings.TrimSpace(req.System) != "" {
		prompt = "System:\n" + strings.TrimSpace(req.System) + "\n\nUser:\n" + prompt
	}

	handle := &bestEffortHandle{startedAt: time.Now()}
	ports.NotifyLaunch(ctx, handle)
	defer handle.markDone()

	turn, err := thread.Run(ctx, codexsdk.TextInput(prompt), &codexsdk.TurnOptions{OutputSchema: req.OutputSchema})
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ports.AgentResult{}, handle, ports.NewProviderError(ports.ProviderErrorCancelled, "codex", ctxErr)
		}
		pe := ports.NewProviderError(ports.ProviderErrorProcessExited, "codex", err)
		handle.setStderrTail(err.Error())
		pe.Stderr = truncateStderr(err.Error())
		return ports.AgentResult{}, handle, pe
	}

	result := ports.AgentResult{
		Text:     turn.FinalResponse,
		Metadata: map[string]any{},
	}
	if turn.Usage != nil {
		result.Usage = &ports.Usage{
			InputTokens:  turn.Usage.InputTokens,
			OutputTokens: turn.Usage.OutputTokens,
			TotalTokens:  turn.Usage.InputTokens + turn.Usage.OutputTokens,
		}
	}
	if req.OutputSchema != nil && turn.FinalResponse != "" {
		var parsed any
		if err := json.Unmarshal([]byte(turn.FinalResponse), &parsed); err == nil {
			result.JSON = parsed
		} else {
			return result, handle, ports.NewProviderError(ports.ProviderErrorProtocolError, "codex", err)
		}
	}
	for _, item := range turn.Items {
		data, _ := json.Marshal(item)
		var asMap map[string]any
		_ = json.Unmarshal(data, &asMap)
		result.RawEvents = append(result.RawEvents, ports.AgentEvent{Type: item.GetType(), Data: asMap})
	}
	return result, handle, nil
}

func (p *Provider) ProviderHealthSelf() error {
	bin := firstNonEmpty(p.codexPath, os.Getenv("CODEX_PATH"))
	if strings.TrimSpace(bin) == "" {
		bin = "codex"
	}
	if _, err := exec.LookPath(bin); err != nil {
		return fmt.Errorf("codex binary %q: %w", bin, err)
	}
	return nil
}

func truncateStderr(s string) string {
	const max = 4096
	if len(s) <= max {
		return s
	}
	return s[:max] + "...(truncated)"
}

var _ ports.AgentProviderWithHandle = (*Provider)(nil)
var _ ports.AgentProviderWithHealth = (*Provider)(nil)
