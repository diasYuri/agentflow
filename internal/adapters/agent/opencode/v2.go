package opencode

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
		return agentv2.Result{}, ports.NewProviderError(ports.ProviderErrorValidationFailed, "opencode", fmt.Errorf("opencode: prompt is required"))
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

		result, token, err := runOpenCodeStream(ctx, p, req, session.ID, prompt, resumeToken, sink)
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

func runOpenCodeStream(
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

	cmd := exec.Command(resolveOpencodePath(p.opencodePath), args...)
	cmd.Env = envMapToList(mergeOpencodeEnv(req.Env))
	if req.WorkingDir != "" {
		cmd.Dir = req.WorkingDir
	}
	cmd.Stdin = bytes.NewReader([]byte(buildPromptForV2(req, prompt)))

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return agentv2.Result{}, "", ports.NewProviderError(ports.ProviderErrorProcessSpawnFailed, "opencode", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return agentv2.Result{}, "", ports.NewProviderError(ports.ProviderErrorProcessSpawnFailed, "opencode", err)
	}
	if err := cmd.Start(); err != nil {
		return agentv2.Result{}, "", ports.NewProviderError(ports.ProviderErrorProcessSpawnFailed, "opencode", err)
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
	scanner.Buffer(make([]byte, 0, 64*1024), maxOpencodeRecordBytes)

	var (
		resultText   string
		sessionToken string
		usage        *ports.Usage
		rawEvents    []agentv2.Event
		lastError    string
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
		ev := map[string]any{}
		if err := json.Unmarshal(line, &ev); err != nil {
			return agentv2.Result{}, sessionToken, ports.NewProviderError(ports.ProviderErrorProtocolError, "opencode", fmt.Errorf("parse event: %w", err))
		}

		if token := extractOpenCodeSessionToken(ev); token != "" {
			sessionToken = token
		}

		k := stringField(ev, "type")
		event := agentv2.Event{
			Time:       time.Now().UTC(),
			Kind:       agentv2.KindTurnDelta,
			SessionID:  sessionToken,
			Provider:   req.Provider,
			RunID:      req.RunID,
			NodeID:     req.NodeID,
			InstanceID: req.InstanceID,
			Attempt:    req.Attempt,
			Raw:        ev,
			Metadata:   map[string]any{"type": k},
		}

		switch k {
		case "session", "session.created", "session.started":
			event.Kind = agentv2.KindSessionStarted
		case "assistant":
			if text := extractText(ev); text != "" {
				resultText = text
				event.Text = text
			}
		case "result":
			event.Kind = agentv2.KindTurnCompleted
			if text := extractText(ev); text != "" {
				resultText = text
				event.Text = text
			}
			if u, ok := ev["usage"]; ok {
				if usage = extractOpencodeUsage(u); usage != nil {
					event.Metadata["usage"] = u
				}
			}
		case "error":
			event.Kind = agentv2.KindTurnFailed
			lastError = firstNonEmpty(
				stringField(ev, "message"),
				stringField(ev, "error"),
				stringField(ev, "text"),
			)
			event.Message = lastError
			event.Retryable = agentv2.IsRetryable(errors.New(lastError))
		case "message_start", "message_end", "step_start", "step_finish", "tool_use", "tool_result":
			event.Kind = agentv2.KindTurnDelta
		}

		rawEvents = append(rawEvents, event)
		_ = sink.Emit(ctx, event)
	}
	if err := scanner.Err(); err != nil {
		return agentv2.Result{}, sessionToken, ports.NewProviderError(ports.ProviderErrorProcessExited, "opencode", fmt.Errorf("read stream: %w", err))
	}

	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return agentv2.Result{}, sessionToken, ports.NewProviderError(ports.ProviderErrorCancelled, "opencode", ctx.Err())
	}
	if waitErr != nil {
		pe := ports.NewProviderError(ports.ProviderErrorProcessExited, "opencode", fmt.Errorf("run opencode: %w", waitErr))
		pe.Stderr = truncateOutput(stderrBuf.String())
		if agentv2.IsRetryable(pe) {
			return agentv2.Result{}, sessionToken, agentv2.NewRetryableError(pe)
		}
		return agentv2.Result{}, sessionToken, pe
	}

	if lastError != "" {
		err := errors.New(lastError)
		if agentv2.IsRetryable(err) {
			return agentv2.Result{}, sessionToken, agentv2.NewRetryableError(err)
		}
		pe := ports.NewProviderError(ports.ProviderErrorProtocolError, "opencode", err)
		pe.Stderr = truncateOutput(stderrBuf.String())
		return agentv2.Result{}, sessionToken, pe
	}

	if resultText == "" {
		return agentv2.Result{}, sessionToken, ports.NewProviderError(ports.ProviderErrorProtocolError, "opencode", fmt.Errorf("opencode stream ended without a result event"))
	}

	result := agentv2.Result{
		Text:      resultText,
		RawEvents: rawEvents,
		Usage:     usage,
		Metadata:  map[string]any{},
	}
	if req.OutputSchema != nil && resultText != "" {
		var parsed any
		if err := json.Unmarshal([]byte(resultText), &parsed); err == nil {
			result.JSON = parsed
		}
	}
	return result, sessionToken, nil
}

func buildV2Args(req agentv2.Request, resumeToken string) ([]string, error) {
	args := []string{"run", "--format", "json", "--print-logs=false"}
	if strings.TrimSpace(resumeToken) != "" {
		args = append(args, "--session", resumeToken)
	} else if req.Session != nil && strings.TrimSpace(req.Session.Token) == "" && req.Session.ID != "" {
		args = append(args, "--continue")
	}
	if strings.TrimSpace(req.Model) != "" {
		args = append(args, "--model", req.Model)
	}
	if agent := stringFromMetadata(req.Metadata, "opencode_agent", "opencode-agent"); agent != "" {
		args = append(args, "--agent", agent)
	}
	if req.WorkingDir != "" {
		args = append(args, "--dir", req.WorkingDir)
	}
	args = append(args, sandboxArgs(req.Sandbox.Mode)...)
	return args, nil
}

func extractOpenCodeSessionToken(payload map[string]any) string {
	for _, key := range []string{"session_id", "sessionId", "sessionID"} {
		if token, ok := payload[key].(string); ok && strings.TrimSpace(token) != "" {
			return token
		}
	}
	for _, key := range []string{"session", "info"} {
		if nested, ok := payload[key].(map[string]any); ok {
			if token := extractOpenCodeSessionToken(nested); token != "" {
				return token
			}
		}
	}
	return ""
}

func continuePrompt(value string) string {
	if strings.TrimSpace(value) != "" {
		return value
	}
	return "continue"
}

func extractOpencodeUsage(raw any) *ports.Usage {
	if raw == nil {
		return nil
	}
	if usageMap, ok := raw.(map[string]any); ok {
		input := intField(usageMap, "input_tokens", "inputTokens", "prompt_tokens", "promptTokens")
		output := intField(usageMap, "output_tokens", "outputTokens", "completion_tokens", "completionTokens")
		total := intField(usageMap, "total_tokens", "totalTokens")
		if total == 0 {
			total = input + output
		}
		if input == 0 && output == 0 && total == 0 {
			return nil
		}
		return &ports.Usage{InputTokens: input, OutputTokens: output, TotalTokens: total}
	}
	return nil
}

func buildPromptForV2(req agentv2.Request, prompt string) string {
	clone := ports.AgentRequest{
		System:       req.System,
		Prompt:       prompt,
		OutputSchema: req.OutputSchema,
	}
	return buildPrompt(clone)
}

var _ agentv2.Provider = (*Provider)(nil)

func (*Provider) CanResumeV2() bool { return true }
