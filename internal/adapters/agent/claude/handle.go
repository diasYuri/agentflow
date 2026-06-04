package claude

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"syscall"
	"time"

	"github.com/diasYuri/agentflow/internal/core/ports"
)

type processHandle struct {
	cmd       *exec.Cmd
	startedAt time.Time
	stderr    *bytes.Buffer
}

func (h *processHandle) PID() int {
	if h.cmd == nil || h.cmd.Process == nil {
		return 0
	}
	return h.cmd.Process.Pid
}

func (h *processHandle) Alive() error {
	if h.cmd == nil || h.cmd.Process == nil {
		return errors.New("claude: no process")
	}
	if err := h.cmd.Process.Signal(syscall.Signal(0)); err != nil {
		return fmt.Errorf("claude pid %d: %w", h.cmd.Process.Pid, err)
	}
	return nil
}

func (h *processHandle) StartedAt() time.Time { return h.startedAt }

func (h *processHandle) Stderr() string {
	if h.stderr == nil {
		return ""
	}
	return h.stderr.String()
}

func (p *Provider) RunWithHandle(ctx context.Context, req ports.AgentRequest) (ports.AgentResult, ports.ProviderHandle, error) {
	args, err := buildArgs(req)
	if err != nil {
		return ports.AgentResult{}, nil, ports.NewProviderError(ports.ProviderErrorValidationFailed, "claude", err)
	}

	cmd := exec.Command(resolveClaudePath(p.claudePath), args...)
	cmd.Env = envMapToList(mergeClaudeEnv(req.Env))
	if req.WorkingDir != "" {
		cmd.Dir = req.WorkingDir
	}
	cmd.Stdin = bytes.NewReader([]byte(req.Prompt))

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		return ports.AgentResult{}, nil, ports.NewProviderError(ports.ProviderErrorProcessSpawnFailed, "claude", err)
	}

	handle := &processHandle{cmd: cmd, startedAt: time.Now(), stderr: &stderr}
	ports.NotifyLaunch(ctx, handle)

	// We deliberately do not use exec.CommandContext here. The runtime
	// watchdog and supervisor own the lifecycle. ctx is still used to
	// cap how long cmd.Wait blocks (so a user cancel can short-circuit
	// Wait while the watchdog separately decides whether to kill).
	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()

	var waitErr error
	select {
	case waitErr = <-waitDone:
	case <-ctx.Done():
		// User-driven cancellation: kill and reap so the subprocess
		// does not orphan. This is the ONLY path that ever calls Kill
		// for a claude provider; the watchdog never does.
		_ = cmd.Process.Kill()
		waitErr = <-waitDone
		return ports.AgentResult{}, handle, ports.NewProviderError(ports.ProviderErrorCancelled, "claude", ctx.Err())
	}

	if waitErr != nil {
		pe := ports.NewProviderError(ports.ProviderErrorProcessExited, "claude", fmt.Errorf("run claude: %w", waitErr))
		pe.Stderr = truncateOutput(stderr.String())
		return ports.AgentResult{}, handle, pe
	}

	result, err := parseClaudeResult(stdout.Bytes(), req.OutputSchema != nil)
	if err != nil {
		pe := ports.NewProviderError(ports.ProviderErrorProtocolError, "claude", fmt.Errorf("parse claude output: %w", err))
		pe.Stderr = truncateOutput(stderr.String())
		return ports.AgentResult{}, handle, pe
	}
	return result, handle, nil
}

// ProviderHealthSelf implements ports.AgentProviderWithHealth.
func (p *Provider) ProviderHealthSelf() error {
	bin := resolveClaudePath(p.claudePath)
	if _, err := exec.LookPath(bin); err != nil {
		return fmt.Errorf("claude binary %q: %w", bin, err)
	}
	return nil
}

var _ ports.AgentProviderWithHandle = (*Provider)(nil)
var _ ports.AgentProviderWithHealth = (*Provider)(nil)
