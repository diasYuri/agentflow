package pi

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/diasYuri/agentflow/internal/core/ports"
)

type processHandle struct {
	cmd       *exec.Cmd
	startedAt time.Time
	stderr    *safeBuffer
	done      <-chan struct{}
}

func (h *processHandle) PID() int {
	if h.cmd == nil || h.cmd.Process == nil {
		return 0
	}
	return h.cmd.Process.Pid
}

func (h *processHandle) Alive() error {
	if h.cmd == nil || h.cmd.Process == nil {
		return errors.New("pi: no process")
	}
	if h.done != nil {
		select {
		case <-h.done:
			return fmt.Errorf("pi pid %d: already exited", h.cmd.Process.Pid)
		default:
		}
	}
	if err := h.cmd.Process.Signal(syscall.Signal(0)); err != nil {
		return fmt.Errorf("pi pid %d: %w", h.cmd.Process.Pid, err)
	}
	return nil
}

func (h *processHandle) StartedAt() time.Time { return h.startedAt }

func killAndReap(cmd *exec.Cmd, done <-chan struct{}) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	_ = cmd.Process.Kill()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		_ = cmd.Process.Signal(syscall.SIGKILL)
		<-done
	}
	return nil
}

func wrapRPCCancel(ctx context.Context, base error, label string) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ports.NewProviderError(ports.ProviderErrorCancelled, "pi", ctxErr)
	}
	return fmt.Errorf("%s: %w", label, base)
}

// safeBuffer wraps bytes.Buffer with a mutex so the OS pipe
// writer and the read paths (String/Bytes) do not race. It also
// caps in-memory size by dropping the oldest bytes once the
// buffer exceeds max. Without the cap, a chatty subprocess
// could grow stderr to GBs and pin the heap until the process
// exits. The total number of dropped bytes is reported as a
// leading marker on String() so callers can tell truncation
// happened.
type safeBuffer struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	max     int
	dropped int
}

func newSafeBuffer(max int) *safeBuffer {
	return &safeBuffer{max: max}
}

func (s *safeBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.max <= 0 {
		_, err := s.buf.Write(p)
		return len(p), err
	}
	if _, err := s.buf.Write(p); err != nil {
		return len(p), err
	}
	if s.buf.Len() > s.max {
		// Keep the most recent s.max bytes. Copy out of
		// the old buffer so the dropped prefix becomes
		// unreachable and the GC can reclaim the backing
		// strings.
		excess := s.buf.Len() - s.max
		s.dropped += excess
		keep := append([]byte(nil), s.buf.Bytes()[excess:]...)
		s.buf.Reset()
		s.buf.Write(keep)
	}
	return len(p), nil
}

func (s *safeBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dropped == 0 {
		return s.buf.String()
	}
	// Leading marker so error messages and logs make the
	// truncation visible without losing the recent stderr.
	return fmt.Sprintf("...[truncated %d bytes]...\n%s", s.dropped, s.buf.String())
}

func piHandleErrorResult(handle ports.ProviderHandle, stderr *safeBuffer, err error) (ports.AgentResult, ports.ProviderHandle, error) {
	pe := ports.AsProviderError(err)
	if pe == nil {
		pe = ports.NewProviderError(ports.ProviderErrorProcessExited, "pi", err)
	}
	if stderr != nil {
		pe.Stderr = truncateOutput(stderr.String())
	}
	return ports.AgentResult{}, handle, pe
}

func finishWithError(ctx context.Context, cmd *exec.Cmd, waited *bool, stderr string, label string, err error) error {
	if waited != nil {
		*waited = true
	}
	_, ctxErr := waitForProcess(ctx, cmd)
	if ctxErr != nil {
		return ctxErr
	}
	return fmt.Errorf("%s: %w: stderr=%q", label, err, truncateOutput(stderr))
}

func waitForProcess(ctx context.Context, cmd *exec.Cmd) (error, error) {
	if cmd == nil {
		return nil, nil
	}
	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()
	select {
	case err := <-done:
		return err, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// RunWithHandle is the canonical pi entry point. It owns the subprocess
// lifecycle: starts the process, returns a live handle to the caller,
// drives the RPC session, then waits for the subprocess to exit
// naturally. Cancellation via ctx is the ONLY path that ever calls Kill.
func (p *Provider) RunWithHandle(ctx context.Context, req ports.AgentRequest) (ports.AgentResult, ports.ProviderHandle, error) {
	args := buildArgs(req)
	cmd := exec.Command(resolvePiPath(p.piPath), args...)
	cmd.Env = envMapToList(mergePiEnv(req.Env))
	if req.WorkingDir != "" {
		cmd.Dir = req.WorkingDir
	}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return ports.AgentResult{}, nil, ports.NewProviderError(ports.ProviderErrorProcessSpawnFailed, "pi", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return ports.AgentResult{}, nil, ports.NewProviderError(ports.ProviderErrorProcessSpawnFailed, "pi", err)
	}
	stderr := newSafeBuffer(maxErrorOutputBytes)
	cmd.Stderr = stderr

	if err := cmd.Start(); err != nil {
		return ports.AgentResult{}, nil, ports.NewProviderError(ports.ProviderErrorProcessSpawnFailed, "pi", err)
	}

	done := make(chan struct{})
	waitErrCh := make(chan error, 1)
	go func() {
		waitErrCh <- cmd.Wait()
		close(done)
	}()
	handle := &processHandle{cmd: cmd, startedAt: time.Now(), stderr: stderr, done: done}
	ports.NotifyLaunch(ctx, handle)

	session := &rpcSession{
		stdin:            stdin,
		reader:           bufio.NewReader(stdout),
		captureRawEvents: p.captureRawEvents,
	}

	prompt := req.Prompt
	if req.OutputSchema != nil {
		prompt = appendJSONOnlyInstruction(prompt)
	}
	text, assistantTextResp, err := session.runTurn(ctx, "agentflow-prompt", prompt)
	if err != nil {
		return piHandleErrorResult(handle, stderr, wrapRPCCancel(ctx, err, "run pi prompt"))
	}
	if strings.TrimSpace(text) == "" && session.lastAgentError != "" {
		return piHandleErrorResult(handle, stderr, wrapRPCCancel(ctx, errors.New(session.lastAgentError), "run pi agent"))
	}

	var parsed any
	var statsResp *rpcMessage
	if req.OutputSchema != nil {
		var firstValidationErr error
		var lastValidationErr error
		parsed, err = validateStructuredOutput(text, req.OutputSchema)
		if err != nil {
			firstValidationErr = err
			lastValidationErr = err
			for retry := 1; retry <= maxStructuredOutputRetries; retry++ {
				retryPrompt := buildStructuredOutputRetryPrompt(req.OutputSchema, lastValidationErr, retry, maxStructuredOutputRetries)
				text, assistantTextResp, err = session.runTurn(ctx, "agentflow-prompt", retryPrompt)
				if err != nil {
					return piHandleErrorResult(handle, stderr, wrapRPCCancel(ctx, err, "run pi structured output retry"))
				}
				if strings.TrimSpace(text) == "" && session.lastAgentError != "" {
					return piHandleErrorResult(handle, stderr, wrapRPCCancel(ctx, errors.New(session.lastAgentError), "run pi agent"))
				}
				parsed, err = validateStructuredOutput(text, req.OutputSchema)
				if err == nil {
					break
				}
				lastValidationErr = err
			}
			if err != nil {
				combined := fmt.Errorf("initial response invalid: %v; retry response invalid: %v; final text=%q", firstValidationErr, lastValidationErr, truncateOutput(text))
				return piHandleErrorResult(handle, stderr, wrapRPCCancel(ctx, combined, "validate pi structured output"))
			}
		}
	}
	statsResp, err = session.requestResponse(ctx, "agentflow-stats", "get_session_stats")
	if err != nil {
		return piHandleErrorResult(handle, stderr, wrapRPCCancel(ctx, err, "get pi session stats"))
	}

	result := ports.AgentResult{
		Text:      text,
		RawEvents: session.rawEvents,
		Metadata: map[string]any{
			"pi": map[string]any{
				"assistant_text": msgToMap(assistantTextResp),
				"session_stats":  msgToMap(statsResp),
			},
		},
	}
	if req.OutputSchema != nil {
		result.JSON = parsed
	}
	if usage := extractUsage(statsResp); usage != nil {
		result.Usage = usage
	}

	_ = stdin.Close()

	select {
	case <-done:
		waitErr := <-waitErrCh
		if waitErr != nil {
			pe := fmt.Errorf("run pi: %w: stderr=%q", waitErr, truncateOutput(stderr.String()))
			return result, handle, pe
		}
	case <-ctx.Done():
		_ = killAndReap(cmd, done)
		return result, handle, ports.NewProviderError(ports.ProviderErrorCancelled, "pi", ctx.Err())
	case <-time.After(5 * time.Second):
		pe := ports.NewProviderError(ports.ProviderErrorHung, "pi", errors.New("pi subprocess did not exit after RPC completion"))
		pe.Stderr = truncateOutput(stderr.String())
		return result, handle, pe
	}
	return result, handle, nil
}

func (p *Provider) ProviderHealthSelf() error {
	bin := resolvePiPath(p.piPath)
	if _, err := os.Stat(bin); err == nil {
		return nil
	}
	if _, err := exec.LookPath(bin); err != nil {
		return fmt.Errorf("pi binary %q: %w", bin, err)
	}
	return nil
}

var _ ports.AgentProviderWithHandle = (*Provider)(nil)
var _ ports.AgentProviderWithHealth = (*Provider)(nil)
