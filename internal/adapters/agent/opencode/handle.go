package opencode

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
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
		return errors.New("opencode: no process")
	}
	if err := h.cmd.Process.Signal(syscall.Signal(0)); err != nil {
		return fmt.Errorf("opencode pid %d: %w", h.cmd.Process.Pid, err)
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
	if strings.TrimSpace(req.Prompt) == "" {
		return ports.AgentResult{}, nil, ports.NewProviderError(ports.ProviderErrorValidationFailed, "opencode", errors.New("opencode: prompt is required"))
	}

	args, err := buildArgs(req)
	if err != nil {
		return ports.AgentResult{}, nil, ports.NewProviderError(ports.ProviderErrorValidationFailed, "opencode", err)
	}

	cmd := exec.Command(resolveOpencodePath(p.opencodePath), args...)
	cmd.Env = envMapToList(mergeOpencodeEnv(req.Env))
	if req.WorkingDir != "" {
		cmd.Dir = req.WorkingDir
	}
	cmd.Stdin = bytes.NewReader([]byte(buildPrompt(req)))

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		return ports.AgentResult{}, nil, ports.NewProviderError(ports.ProviderErrorProcessSpawnFailed, "opencode", fmt.Errorf("start opencode: %w", err))
	}

	handle := &processHandle{cmd: cmd, startedAt: time.Now(), stderr: &stderr}
	ports.NotifyLaunch(ctx, handle)

	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()

	var waitErr error
	select {
	case waitErr = <-waitDone:
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		waitErr = <-waitDone
		return ports.AgentResult{}, handle, ports.NewProviderError(ports.ProviderErrorCancelled, "opencode", ctx.Err())
	}

	if waitErr != nil {
		pe := ports.NewProviderError(ports.ProviderErrorProcessExited, "opencode", fmt.Errorf("run opencode: %w", waitErr))
		pe.Stderr = truncateOutput(stderr.String())
		return ports.AgentResult{}, handle, pe
	}

	result, err := parseOpencodeStream(stdout.Bytes(), req.OutputSchema != nil)
	if err != nil {
		pe := ports.NewProviderError(ports.ProviderErrorProtocolError, "opencode", fmt.Errorf("parse opencode output: %w", err))
		pe.Stderr = truncateOutput(stderr.String())
		return ports.AgentResult{}, handle, pe
	}
	return result, handle, nil
}

func (p *Provider) ProviderHealthSelf() error {
	bin := resolveOpencodePath(p.opencodePath)
	if _, err := exec.LookPath(bin); err != nil {
		return fmt.Errorf("opencode binary %q: %w", bin, err)
	}
	return nil
}

var _ ports.AgentProviderWithHandle = (*Provider)(nil)
var _ ports.AgentProviderWithHealth = (*Provider)(nil)
