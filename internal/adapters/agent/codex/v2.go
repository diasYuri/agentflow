package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	codexsdk "github.com/diasYuri/go-codex-sdk"

	"github.com/diasYuri/agentflow/internal/agentv2"
	"github.com/diasYuri/agentflow/internal/core/ports"
)

func (p *Provider) RunV2(ctx context.Context, req agentv2.Request, sink agentv2.Sink) (agentv2.Result, error) {
	if sink == nil {
		sink = agentv2.NoopSink{}
	}
	if strings.TrimSpace(req.Prompt) == "" && strings.TrimSpace(req.ContinuePrompt) == "" {
		return agentv2.Result{}, ports.NewProviderError(ports.ProviderErrorValidationFailed, "codex", fmt.Errorf("prompt is required"))
	}

	client, err := codexsdk.New(&codexsdk.CodexOptions{
		CodexPathOverride: firstNonEmpty(p.codexPath, strings.TrimSpace(req.Env["CODEX_PATH"])),
		APIKey:            strings.TrimSpace(req.Env["OPENAI_API_KEY"]),
		Env:               mergeCodexEnv(req.Env),
	})
	if err != nil {
		return agentv2.Result{}, ports.NewProviderError(ports.ProviderErrorProcessSpawnFailed, "codex", err)
	}

	options := &codexsdk.ThreadOptions{
		Model:            firstNonEmpty(req.Model, strings.TrimSpace(req.Env["CODEX_MODEL"])),
		SandboxMode:      normalizeSandboxMode(firstNonEmpty(req.Sandbox.Mode, strings.TrimSpace(req.Env["CODEX_SANDBOX"]))),
		ApprovalPolicy:   codexsdk.ApprovalModeNever,
		WorkingDirectory: req.WorkingDir,
		SkipGitRepoCheck: true,
	}

	thread := client.StartThread(options)
	if req.Session != nil && strings.TrimSpace(req.Session.Token) != "" {
		thread = client.ResumeThread(req.Session.Token, options)
	}

	maxRetries := req.MaxRetries
	if maxRetries < 0 {
		maxRetries = 0
	}

	session := newCodexSession(req.Provider)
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
	if req.Session != nil && strings.TrimSpace(req.Session.Token) != "" && strings.TrimSpace(req.ContinuePrompt) != "" {
		prompt = req.ContinuePrompt
	}

	var lastErr error
	var result agentv2.Result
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

		turn, threadID, rawEvents, err := runCodexStream(ctx, thread, prompt, req, sink, session.ID)
		if err != nil {
			lastErr = err
			if ctxErr := ctx.Err(); ctxErr != nil {
				return agentv2.Result{}, ports.NewProviderError(ports.ProviderErrorCancelled, "codex", ctxErr)
			}
			if agentv2.IsRetryable(err) && attempt < maxRetries {
				continue
			}
			return agentv2.Result{}, err
		}

		token := threadID
		if token == "" {
			if id, ok := thread.ID(); ok {
				token = id
			}
		}
		if token != "" {
			session.Token = token
			session.Metadata["session_id"] = token
			_ = sink.Emit(ctx, agentv2.Event{
				Time:       time.Now().UTC(),
				Kind:       agentv2.KindSessionResumed,
				SessionID:  session.ID,
				Provider:   req.Provider,
				RunID:      req.RunID,
				NodeID:     req.NodeID,
				InstanceID: req.InstanceID,
				Attempt:    req.Attempt,
				Metadata:   map[string]any{"session_id": token},
			})
		}

		result = agentv2.Result{
			Text:      turn.FinalResponse,
			RawEvents: rawEvents,
			Usage:     convertCodexUsage(turn.Usage),
			Metadata:  map[string]any{},
			Session:   &session,
		}
		if token != "" {
			result.Metadata["session_id"] = token
		}
		if result.Usage != nil {
			result.Metadata["codex_usage"] = map[string]any{
				"input_tokens":  result.Usage.InputTokens,
				"output_tokens": result.Usage.OutputTokens,
				"total_tokens":  result.Usage.TotalTokens,
			}
		}
		if req.OutputSchema != nil && turn.FinalResponse != "" {
			var parsed any
			if err := json.Unmarshal([]byte(turn.FinalResponse), &parsed); err == nil {
				result.JSON = parsed
			}
		}
		return result, nil
	}

	return agentv2.Result{}, lastErr
}

func runCodexStream(ctx context.Context, thread *codexsdk.Thread, prompt string, req agentv2.Request, sink agentv2.Sink, sessionID string) (*codexsdk.Turn, string, []agentv2.Event, error) {
	if thread == nil {
		return nil, "", nil, fmt.Errorf("codex thread is nil")
	}
	if sink == nil {
		sink = agentv2.NoopSink{}
	}

	events, errs := thread.RunStreamed(ctx, codexsdk.TextInput(prompt), &codexsdk.TurnOptions{OutputSchema: req.OutputSchema})

	turn := &codexsdk.Turn{Items: make([]codexsdk.ThreadItem, 0)}
	var rawEvents []agentv2.Event
	var threadID string
	var turnFailure string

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

	for event := range events {
		raw := map[string]any{}
		if data, err := json.Marshal(event); err == nil {
			_ = json.Unmarshal(data, &raw)
		}
		mapped := agentv2.Event{
			Time:       time.Now().UTC(),
			Kind:       agentv2.KindTurnDelta,
			SessionID:  threadID,
			Provider:   req.Provider,
			RunID:      req.RunID,
			NodeID:     req.NodeID,
			InstanceID: req.InstanceID,
			Attempt:    req.Attempt,
			Raw:        raw,
			Metadata:   map[string]any{"type": event.Type},
		}

		switch event.Type {
		case "thread.started":
			threadID = event.ThreadID
			mapped.Kind = agentv2.KindSessionStarted
			mapped.SessionID = threadID
			mapped.Metadata["thread_id"] = event.ThreadID
		case "item.completed":
			if event.Item != nil {
				itemData := map[string]any{}
				if data, err := json.Marshal(event.Item); err == nil {
					_ = json.Unmarshal(data, &itemData)
				}
				mapped.Raw = itemData
				mapped.Metadata["item_type"] = event.Item.GetType()
				mapped.Metadata["item_id"] = event.Item.GetID()
				switch item := event.Item.(type) {
				case *codexsdk.AgentMessageItem:
					turn.FinalResponse = item.Text
					turn.Items = append(turn.Items, event.Item)
					mapped.Text = item.Text
				case *codexsdk.ReasoningItem:
					mapped.Metadata["reasoning"] = item.Text
				case *codexsdk.McpToolCallItem:
					mapped.Kind = agentv2.KindTurnTool
					mapped.Metadata["tool"] = item.Tool
					if item.Result != nil {
						mapped.Metadata["tool_result"] = item.Result
					}
				case *codexsdk.ErrorItem:
					mapped.Kind = agentv2.KindProviderError
					mapped.Message = item.Message
				}
			}
		case "turn.completed":
			turn.Usage = event.Usage
			mapped.Kind = agentv2.KindTurnCompleted
			mapped.Metadata["usage"] = event.Usage
		case "turn.failed":
			mapped.Kind = agentv2.KindTurnFailed
			if event.Error != nil {
				mapped.Message = event.Error.Message
				turnFailure = event.Error.Message
				if event.Error.Message != "" {
					err := errors.New(event.Error.Message)
					_ = sink.Emit(ctx, agentv2.Event{
						Time:       time.Now().UTC(),
						Kind:       agentv2.KindProviderError,
						SessionID:  threadID,
						Provider:   req.Provider,
						RunID:      req.RunID,
						NodeID:     req.NodeID,
						InstanceID: req.InstanceID,
						Attempt:    req.Attempt,
						Message:    event.Error.Message,
						Retryable:  agentv2.IsRetryable(err),
					})
				}
			}
		}

		rawEvents = append(rawEvents, mapped)
		_ = sink.Emit(ctx, mapped)
	}

	if err := <-errs; err != nil {
		if turnFailure == "" {
			turnFailure = err.Error()
		}
		return nil, threadID, rawEvents, agentv2.NewRetryableError(err)
	}
	if turnFailure != "" {
		err := fmt.Errorf("%s", turnFailure)
		if agentv2.IsRetryable(err) {
			return nil, threadID, rawEvents, agentv2.NewRetryableError(err)
		}
		return nil, threadID, rawEvents, err
	}
	return turn, threadID, rawEvents, nil
}

func continuePrompt(value string) string {
	if strings.TrimSpace(value) != "" {
		return value
	}
	return "continue"
}

func convertCodexUsage(usage *codexsdk.Usage) *ports.Usage {
	if usage == nil {
		return nil
	}
	total := usage.InputTokens + usage.OutputTokens
	return &ports.Usage{
		InputTokens:  usage.InputTokens,
		OutputTokens: usage.OutputTokens,
		TotalTokens:  total,
	}
}

func newCodexSession(provider string) agentv2.Session {
	session := agentv2.NewSession(provider)
	session.Metadata = map[string]any{}
	return session
}

func (*Provider) CanResumeV2() bool { return true }

var _ agentv2.Provider = (*Provider)(nil)
