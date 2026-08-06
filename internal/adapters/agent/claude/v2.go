package claude

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
		return agentv2.Result{}, ports.NewProviderError(ports.ProviderErrorValidationFailed, "claude", fmt.Errorf("prompt is required"))
	}

	maxRetries := req.MaxRetries
	if maxRetries < 0 {
		maxRetries = 0
	}

	session := agentv2.NewSession(req.Provider)
	if req.Session != nil {
		session = *req.Session
		if session.Provider == "" {
			session.Provider = req.Provider
		}
	}
	session.Provider = req.Provider
	if session.Metadata == nil {
		session.Metadata = map[string]any{}
	}

	prompt := req.Prompt
	resumeToken := ""
	if req.Session != nil {
		resumeToken = strings.TrimSpace(req.Session.Token)
	}
	if resumeToken != "" && strings.TrimSpace(req.ContinuePrompt) != "" {
		prompt = req.ContinuePrompt
	}

	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			_ = sink.Emit(ctx, agentv2.Event{
				Time:       time.Now().UTC(),
				Kind:       agentv2.KindTurnRetrying,
				SessionID:  session.ID,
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

		result, token, err := runClaudeStream(ctx, p, req, session.ID, prompt, resumeToken, sink)
		if err != nil {
			lastErr = err
			if agentv2.IsRetryable(err) && attempt < maxRetries {
				resumeToken = session.Token
				continue
			}
			return agentv2.Result{}, err
		}

		if token != "" {
			session.Token = token
			session.Metadata["session_id"] = token
		}
		result.Session = &session
		if result.Metadata == nil {
			result.Metadata = map[string]any{}
		}
		if token != "" {
			result.Metadata["session_id"] = token
		}
		return result, nil
	}

	return agentv2.Result{}, lastErr
}

func runClaudeStream(
	ctx context.Context,
	p *Provider,
	req agentv2.Request,
	sessionID string,
	prompt string,
	resumeToken string,
	sink agentv2.Sink,
) (agentv2.Result, string, error) {
	args, err := buildV2Args(req, resumeToken)
	if err != nil {
		return agentv2.Result{}, "", err
	}

	cmd := exec.Command(resolveClaudePath(p.claudePath), args...)
	cmd.Env = envMapToList(mergeClaudeEnv(req.Env))
	if req.WorkingDir != "" {
		cmd.Dir = req.WorkingDir
	}
	cmd.Stdin = bytes.NewReader([]byte(prompt))

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return agentv2.Result{}, "", ports.NewProviderError(ports.ProviderErrorProcessSpawnFailed, "claude", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return agentv2.Result{}, "", ports.NewProviderError(ports.ProviderErrorProcessSpawnFailed, "claude", err)
	}

	if err := cmd.Start(); err != nil {
		return agentv2.Result{}, "", ports.NewProviderError(ports.ProviderErrorProcessSpawnFailed, "claude", err)
	}

	var stderrBuf bytes.Buffer
	go func() {
		_, _ = io.Copy(&stderrBuf, stderr)
	}()
	go func() {
		<-ctx.Done()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	}()

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 1<<20)

	var (
		resultText   string
		sessionToken string
		usage        *ports.Usage
		rawEvents    []agentv2.Event
		lastError    string
		lastKind     agentv2.Kind
	)

	_ = sink.Emit(ctx, agentv2.Event{
		Time:       time.Now().UTC(),
		Kind:       agentv2.KindTurnStarted,
		SessionID:  sessionID,
		Provider:   req.Provider,
		RunID:      req.RunID,
		NodeID:     req.NodeID,
		InstanceID: req.InstanceID,
		Attempt:    req.Attempt,
		Text:       prompt,
	})

	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		msg := map[string]any{}
		if err := json.Unmarshal(line, &msg); err != nil {
			return agentv2.Result{}, sessionToken, ports.NewProviderError(ports.ProviderErrorProtocolError, "claude", fmt.Errorf("parse stream message: %w", err))
		}

		kind := stringField(msg, "type")
		event := agentv2.Event{
			Time:       time.Now().UTC(),
			Kind:       agentv2.KindTurnDelta,
			SessionID:  sessionToken,
			Provider:   req.Provider,
			RunID:      req.RunID,
			NodeID:     req.NodeID,
			InstanceID: req.InstanceID,
			Attempt:    req.Attempt,
			Raw:        msg,
			Metadata:   map[string]any{"type": kind, "subtype": stringField(msg, "subtype")},
		}

		if sid := stringField(msg, "session_id", "sessionID", "sessionId"); sid != "" {
			sessionToken = sid
			event.SessionID = sid
		}

		switch kind {
		case "system":
			if stringField(msg, "subtype") == "init" {
				event.Kind = agentv2.KindSessionStarted
				event.Metadata["tools"] = msg["tools"]
				event.Metadata["model"] = msg["model"]
				if event.SessionID != "" {
					event.Metadata["session_id"] = event.SessionID
				}
			}
		case "assistant":
			if text := extractClaudeMessageText(msg); text != "" {
				resultText = text
				event.Kind = agentv2.KindTurnDelta
				event.Text = text
			}
		case "user":
			event.Kind = agentv2.KindTurnDelta
		case "result":
			if boolField(msg, "is_error") {
				event.Kind = agentv2.KindTurnFailed
				lastKind = event.Kind
				lastError = strings.TrimSpace(firstNonEmpty(
					stringField(msg, "result"),
					stringField(msg, "message"),
					stringField(msg, "error"),
					stringField(msg, "subtype"),
				))
				event.Message = lastError
				event.Retryable = agentv2.IsRetryable(errors.New(lastError))
				rawEvents = append(rawEvents, event)
				_ = sink.Emit(ctx, event)
				continue
			}
			event.Kind = agentv2.KindTurnCompleted
			event.Text = firstNonEmpty(stringField(msg, "result"), resultText)
			if event.Text != "" {
				resultText = event.Text
			}
			if cost, ok := floatField(msg, "total_cost_usd", "totalCostUsd"); ok {
				event.Metadata["cost_usd"] = cost
			}
			if usage == nil {
				usage = claudeUsageFromMessage(msg)
			}
		}

		rawEvents = append(rawEvents, event)
		_ = sink.Emit(ctx, event)
	}
	if err := scanner.Err(); err != nil {
		return agentv2.Result{}, sessionToken, ports.NewProviderError(ports.ProviderErrorProcessExited, "claude", fmt.Errorf("read stream: %w", err))
	}

	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return agentv2.Result{}, sessionToken, ports.NewProviderError(ports.ProviderErrorCancelled, "claude", ctx.Err())
	}
	if waitErr != nil {
		pe := ports.NewProviderError(ports.ProviderErrorProcessExited, "claude", fmt.Errorf("run claude: %w", waitErr))
		pe.Stderr = truncateOutput(stderrBuf.String())
		if agentv2.IsRetryable(pe) {
			return agentv2.Result{}, sessionToken, agentv2.NewRetryableError(pe)
		}
		return agentv2.Result{}, sessionToken, pe
	}

	if lastKind == agentv2.KindTurnFailed || lastError != "" {
		err := errors.New(lastError)
		if lastError == "" {
			err = errors.New("claude reported error")
		}
		if agentv2.IsRetryable(err) {
			return agentv2.Result{}, sessionToken, agentv2.NewRetryableError(err)
		}
		pe := ports.NewProviderError(ports.ProviderErrorProtocolError, "claude", err)
		pe.Stderr = truncateOutput(stderrBuf.String())
		return agentv2.Result{}, sessionToken, pe
	}

	result := agentv2.Result{
		Text:      firstNonEmpty(resultText),
		RawEvents: rawEvents,
		Usage:     usage,
		Metadata:  map[string]any{},
	}
	if req.OutputSchema != nil && result.Text != "" {
		var parsed any
		if err := json.Unmarshal([]byte(result.Text), &parsed); err == nil {
			result.JSON = parsed
		}
	}
	return result, sessionToken, nil
}

func buildV2Args(req agentv2.Request, resumeToken string) ([]string, error) {
	args := []string{"-p", "--output-format", "stream-json"}
	if strings.TrimSpace(resumeToken) != "" {
		args = append(args, "--resume", resumeToken)
	}
	if strings.TrimSpace(req.Model) != "" {
		args = append(args, "--model", req.Model)
	}
	if strings.TrimSpace(req.System) != "" {
		args = append(args, "--append-system-prompt", req.System)
	}
	if req.OutputSchema != nil {
		schema, err := json.Marshal(req.OutputSchema)
		if err != nil {
			return nil, fmt.Errorf("marshal output schema: %w", err)
		}
		args = append(args, "--json-schema", string(schema))
	}
	args = append(args, sandboxArgs(req.Sandbox.Mode)...)
	return args, nil
}

func extractClaudeMessageText(payload map[string]any) string {
	message, ok := payload["message"].(map[string]any)
	if !ok {
		return ""
	}
	if content, ok := message["content"]; ok {
		return extractText(map[string]any{"content": content})
	}
	return ""
}

func claudeUsageFromMessage(payload map[string]any) *ports.Usage {
	usage, ok := payload["usage"].(map[string]any)
	if !ok {
		return nil
	}
	input := intField(usage, "input_tokens", "inputTokens")
	output := intField(usage, "output_tokens", "outputTokens")
	cacheRead := intField(usage, "cache_read_input_tokens", "cacheReadInputTokens")
	cacheCreate := intField(usage, "cache_creation_input_tokens", "cacheCreationInputTokens")
	total := intField(usage, "total_tokens", "totalTokens")
	if total == 0 {
		total = input + cacheRead + cacheCreate + output
	}
	if input == 0 && output == 0 && cacheRead == 0 && cacheCreate == 0 && total == 0 {
		return nil
	}
	return &ports.Usage{InputTokens: input, OutputTokens: output, TotalTokens: total}
}

func boolField(payload map[string]any, keys ...string) bool {
	for _, key := range keys {
		if value, ok := payload[key].(bool); ok {
			return value
		}
	}
	return false
}

func floatField(payload map[string]any, keys ...string) (float64, bool) {
	for _, key := range keys {
		switch value := payload[key].(type) {
		case float64:
			return value, true
		case int:
			return float64(value), true
		}
	}
	return 0, false
}

func continuePrompt(value string) string {
	if strings.TrimSpace(value) != "" {
		return value
	}
	return "continue"
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

var _ agentv2.Provider = (*Provider)(nil)

func (*Provider) CanResumeV2() bool { return true }
