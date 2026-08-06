package pi

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/diasYuri/agentflow/internal/agentv2"
	"github.com/diasYuri/agentflow/internal/core/ports"
)

func (p *Provider) RunV2(ctx context.Context, req agentv2.Request, sink agentv2.Sink) (agentv2.Result, error) {
	if sink == nil {
		sink = agentv2.NoopSink{}
	}
	if strings.TrimSpace(req.Prompt) == "" && strings.TrimSpace(req.ContinuePrompt) == "" {
		return agentv2.Result{}, ports.NewProviderError(ports.ProviderErrorValidationFailed, "pi", fmt.Errorf("prompt is required"))
	}

	args := buildArgs(ports.AgentRequest{
		RunID:        req.RunID,
		NodeID:       req.NodeID,
		InstanceID:   req.InstanceID,
		Attempt:      req.Attempt,
		Provider:     req.Provider,
		Model:        req.Model,
		System:       req.System,
		Prompt:       req.Prompt,
		WorkingDir:   req.WorkingDir,
		Env:          req.Env,
		OutputSchema: req.OutputSchema,
		Metadata:     req.Metadata,
		Sandbox:      req.Sandbox,
	})

	cmd := exec.Command(resolvePiPath(p.piPath), args...)
	cmd.Env = envMapToList(mergePiEnv(req.Env))
	if req.WorkingDir != "" {
		cmd.Dir = req.WorkingDir
	}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return agentv2.Result{}, ports.NewProviderError(ports.ProviderErrorProcessSpawnFailed, "pi", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return agentv2.Result{}, ports.NewProviderError(ports.ProviderErrorProcessSpawnFailed, "pi", err)
	}
	stderr := newSafeBuffer(maxErrorOutputBytes)
	cmd.Stderr = stderr

	if err := cmd.Start(); err != nil {
		return agentv2.Result{}, ports.NewProviderError(ports.ProviderErrorProcessSpawnFailed, "pi", err)
	}

	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	go func() {
		select {
		case <-ctx.Done():
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
		case <-done:
		}
	}()

	session := &rpcSession{
		stdin:    stdin,
		reader:   bufio.NewReader(stdout),
		sink:     sink,
		provider: req.Provider,
		runID:    req.RunID,
		nodeID:   req.NodeID,
		// captureRawEvents stays false in v2: the sink is the
		// single source of truth and emits each event live. The
		// rawEvents buffer would duplicate the same payloads
		// (including every message_update Data map) for every
		// turn and every structured-output retry, pinning heap
		// until the result goes out of scope.
		instanceID: req.InstanceID,
		attempt:    req.Attempt,
	}
	if req.Session != nil && strings.TrimSpace(req.Session.Token) != "" {
		session.sessionID = req.Session.Token
	}

	prompt := req.Prompt
	if req.Session != nil && strings.TrimSpace(req.Session.Token) != "" && strings.TrimSpace(req.ContinuePrompt) != "" {
		prompt = req.ContinuePrompt
	}

	maxRetries := req.MaxRetries
	if maxRetries < 0 {
		maxRetries = 0
	}
	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			_ = sink.Emit(ctx, agentv2.Event{
				Time:       time.Now().UTC(),
				Kind:       agentv2.KindTurnRetrying,
				SessionID:  session.sessionID,
				Provider:   req.Provider,
				RunID:      req.RunID,
				NodeID:     req.NodeID,
				InstanceID: req.InstanceID,
				Attempt:    req.Attempt,
				Retry:      attempt,
				Text:       prompt,
			})
			prompt = continuePrompt(req.ContinuePrompt)
		}

		_ = sink.Emit(ctx, agentv2.Event{
			Time:       time.Now().UTC(),
			Kind:       agentv2.KindTurnStarted,
			SessionID:  session.sessionID,
			Provider:   req.Provider,
			RunID:      req.RunID,
			NodeID:     req.NodeID,
			InstanceID: req.InstanceID,
			Attempt:    req.Attempt,
			Text:       prompt,
		})

		text, assistantTextResp, err := session.runTurn(ctx, "agentflow-prompt", prompt)
		if err != nil {
			lastErr = err
			if agentv2.IsRetryable(err) && attempt < maxRetries {
				continue
			}
			return agentv2.Result{}, wrapRPCCancel(ctx, err, "run pi agent")
		}
		if strings.TrimSpace(text) == "" && session.lastAgentError != "" {
			err := errors.New(session.lastAgentError)
			if agentv2.IsRetryable(err) && attempt < maxRetries {
				continue
			}
			return agentv2.Result{}, wrapRPCCancel(ctx, err, "run pi agent")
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
						return agentv2.Result{}, wrapRPCCancel(ctx, err, "run pi structured output retry")
					}
					if strings.TrimSpace(text) == "" && session.lastAgentError != "" {
						err := errors.New(session.lastAgentError)
						return agentv2.Result{}, wrapRPCCancel(ctx, err, "run pi agent")
					}
					parsed, err = validateStructuredOutput(text, req.OutputSchema)
					if err == nil {
						break
					}
					lastValidationErr = err
				}
				if err != nil {
					combined := fmt.Errorf("initial response invalid: %v; retry response invalid: %v; final text=%q", firstValidationErr, lastValidationErr, truncateOutput(text))
					return agentv2.Result{}, wrapRPCCancel(ctx, combined, "validate pi structured output")
				}
			}
		}

		statsResp, err = session.requestResponse(ctx, "agentflow-stats", "get_session_stats")
		if err != nil {
			return agentv2.Result{}, wrapRPCCancel(ctx, err, "get pi session stats")
		}

		result := agentv2.Result{
			Text: text,
			Metadata: map[string]any{
				"pi": map[string]any{
					"assistant_text": msgToMap(assistantTextResp),
					"session_stats":  msgToMap(statsResp),
				},
			},
			Session: &agentv2.Session{
				ID:        session.sessionID,
				Provider:  req.Provider,
				Token:     session.sessionID,
				CreatedAt: time.Now().UTC(),
				UpdatedAt: time.Now().UTC(),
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
		case <-ctx.Done():
			_ = killAndReap(cmd, done)
			return result, ports.NewProviderError(ports.ProviderErrorCancelled, "pi", ctx.Err())
		case <-time.After(5 * time.Second):
			pe := ports.NewProviderError(ports.ProviderErrorHung, "pi", errors.New("pi subprocess did not exit after RPC completion"))
			pe.Stderr = truncateOutput(stderr.String())
			return result, pe
		}
		return result, nil
	}

	_ = stdin.Close()
	_ = killAndReap(cmd, done)
	return agentv2.Result{}, lastErr
}

func convertPiEvents(events []ports.AgentEvent) []agentv2.Event {
	out := make([]agentv2.Event, 0, len(events))
	for _, ev := range events {
		out = append(out, agentv2.Event{
			Time:     time.Now().UTC(),
			Kind:     agentv2.KindTurnDelta,
			Raw:      ev,
			Metadata: map[string]any{"type": ev.Type},
		})
	}
	return out
}

func continuePrompt(value string) string {
	if strings.TrimSpace(value) != "" {
		return value
	}
	return "continue"
}

var _ agentv2.Provider = (*Provider)(nil)
