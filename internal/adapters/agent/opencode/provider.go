package opencode

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"

	"github.com/diasYuri/agentflow/internal/core/ports"
)

const (
	maxErrorOutputBytes    = 4096
	maxOpencodeRecordBytes = 1 << 20 // 1 MiB
)

type Provider struct {
	opencodePath string
}

func New(opencodePath string) *Provider {
	return &Provider{opencodePath: opencodePath}
}

func (p *Provider) Run(ctx context.Context, req ports.AgentRequest) (ports.AgentResult, error) {
	res, _, err := p.RunWithHandle(ctx, req)
	return res, err
}

func buildArgs(req ports.AgentRequest) ([]string, error) {
	args := []string{"run", "--format", "json", "--print-logs=false"}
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

func resolveOpencodePath(override string) string {
	if strings.TrimSpace(override) != "" {
		return override
	}
	if envPath := strings.TrimSpace(os.Getenv("OPENCODE_PATH")); envPath != "" {
		return envPath
	}
	if path, err := exec.LookPath("opencode"); err == nil {
		return path
	}
	return "opencode"
}

func sandboxArgs(mode string) []string {
	switch strings.TrimSpace(mode) {
	case "workspace-write":
		return []string{"--dangerously-skip-permissions"}
	default:
		return nil
	}
}

func mergeOpencodeEnv(overrides map[string]string) map[string]string {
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

func envMapToList(env map[string]string) []string {
	items := make([]string, 0, len(env))
	for key, value := range env {
		items = append(items, key+"="+value)
	}
	sort.Strings(items)
	return items
}

func buildPrompt(req ports.AgentRequest) string {
	var b strings.Builder
	if system := strings.TrimSpace(req.System); system != "" {
		b.WriteString("SYSTEM:\n")
		b.WriteString(system)
		b.WriteString("\n\n")
	}
	b.WriteString("USER:\n")
	b.WriteString(req.Prompt)
	if req.OutputSchema != nil {
		b.WriteString("\n\n")
		b.WriteString("Respond strictly with a single JSON object that matches this schema. ")
		b.WriteString("Do not include any prose, code fences, or commentary outside the JSON.\n")
		if schema, err := json.Marshal(req.OutputSchema); err == nil {
			b.WriteString("Schema:\n")
			b.Write(schema)
			b.WriteString("\n")
		}
	}
	return b.String()
}

func parseOpencodeStream(data []byte, parseStructuredOutput bool) (ports.AgentResult, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return ports.AgentResult{}, errors.New("empty output")
	}

	result := ports.AgentResult{
		RawEvents: []ports.AgentEvent{},
		Metadata:  map[string]any{},
	}

	scanner := bufio.NewScanner(bytes.NewReader(trimmed))
	scanner.Buffer(make([]byte, 0, 64*1024), maxOpencodeRecordBytes)

	var (
		terminalText  string
		terminalFound bool
		errMessage    string
		isErr         bool
		usageRaw      any
		usageCaptured bool
		stopReason    string
	)

	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var ev map[string]any
		if err := json.Unmarshal(line, &ev); err != nil {
			return ports.AgentResult{}, fmt.Errorf("parse event: %w", err)
		}
		evType := stringField(ev, "type")
		result.RawEvents = append(result.RawEvents, ports.AgentEvent{Type: evType, Data: ev})
		switch evType {
		case "error":
			isErr = true
			errMessage = firstNonEmpty(
				stringField(ev, "message"),
				stringField(ev, "error"),
				errMessage,
			)
		case "result":
			text := extractText(ev)
			if text != "" {
				terminalText = text
				terminalFound = true
			}
			if u, ok := ev["usage"]; ok {
				usageRaw = u
				usageCaptured = true
			}
			if sr := stringField(ev, "stopReason", "stop_reason"); sr != "" {
				stopReason = sr
			}
		case "assistant":
			if !terminalFound {
				if text := extractText(ev); text != "" {
					terminalText = text
				}
			}
			if u, ok := ev["usage"]; ok && !usageCaptured {
				usageRaw = u
				usageCaptured = true
			}
		case "tool_use", "tool_result", "step_start", "step_finish", "message_start", "message_end", "system":
		default:
		}
	}
	if err := scanner.Err(); err != nil {
		return ports.AgentResult{}, fmt.Errorf("read stream: %w", err)
	}

	if isErr {
		parts := []string{"opencode reported error"}
		if errMessage != "" {
			parts = append(parts, "message="+truncateOutput(errMessage))
		}
		return ports.AgentResult{}, errors.New(strings.Join(parts, " "))
	}

	if terminalText == "" {
		return ports.AgentResult{}, errors.New("opencode stream ended without a result event")
	}

	result.Text = terminalText
	if stopReason != "" {
		result.Metadata["opencode_stop_reason"] = stopReason
	}
	if usageCaptured {
		if usage, raw := extractUsage(usageRaw); usage != nil {
			result.Usage = usage
			if raw != nil {
				result.Metadata["opencode_usage"] = raw
			}
		}
	}

	if parseStructuredOutput && terminalText != "" {
		var parsed any
		if err := json.Unmarshal([]byte(terminalText), &parsed); err == nil {
			result.JSON = parsed
		}
	}
	return result, nil
}

func extractText(payload map[string]any) string {
	if text, ok := payload["text"].(string); ok {
		return text
	}
	if message, ok := payload["message"].(string); ok {
		return message
	}
	if content, ok := payload["content"].([]any); ok {
		var parts []string
		for _, item := range content {
			switch value := item.(type) {
			case string:
				parts = append(parts, value)
			case map[string]any:
				if text, ok := value["text"].(string); ok {
					parts = append(parts, text)
				}
			}
		}
		return strings.Join(parts, "")
	}
	return ""
}

func extractUsage(raw any) (*ports.Usage, map[string]any) {
	if raw == nil {
		return nil, nil
	}
	if u, ok := raw.(map[string]any); ok {
		input := intField(u, "input_tokens", "inputTokens", "prompt_tokens", "promptTokens")
		output := intField(u, "output_tokens", "outputTokens", "completion_tokens", "completionTokens")
		total := intField(u, "total_tokens", "totalTokens")
		if total == 0 {
			total = input + output
		}
		if input == 0 && output == 0 && total == 0 {
			return nil, nil
		}
		usage := &ports.Usage{InputTokens: input, OutputTokens: output, TotalTokens: total}
		return usage, u
	}
	return nil, nil
}

func stringField(payload map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := payload[key].(string); ok {
			return value
		}
	}
	return ""
}

func intField(payload map[string]any, keys ...string) int {
	for _, key := range keys {
		switch value := payload[key].(type) {
		case float64:
			return int(value)
		case int:
			return value
		case json.Number:
			number, _ := value.Int64()
			return int(number)
		}
	}
	return 0
}

func stringFromMetadata(meta map[string]any, keys ...string) string {
	if meta == nil {
		return ""
	}
	for _, key := range keys {
		if v, ok := meta[key].(string); ok {
			return v
		}
	}
	return ""
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func truncateOutput(value string) string {
	if len(value) <= maxErrorOutputBytes {
		return value
	}
	return value[:maxErrorOutputBytes] + "...(truncated)"
}
