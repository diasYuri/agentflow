package pi

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestShouldExtractUsage_coverNilZeroAndDerivedTotals(t *testing.T) {
	t.Run("should return nil when there is no data payload", func(t *testing.T) {
		if usage := extractUsage(&rpcMessage{}); usage != nil {
			t.Fatalf("expected nil usage, got %#v", usage)
		}
	})

	t.Run("should return nil when the data payload has no tokens", func(t *testing.T) {
		msg := &rpcMessage{Data: []byte(`{"text":"hello"}`)}
		if usage := extractUsage(msg); usage != nil {
			t.Fatalf("expected nil usage, got %#v", usage)
		}
	})

	t.Run("should derive the total token count when the response omits it", func(t *testing.T) {
		msg := &rpcMessage{Data: []byte(`{"tokens":{"input":5,"output":6,"total":0}}`)}
		usage := extractUsage(msg)
		if usage == nil || usage.TotalTokens != 11 {
			t.Fatalf("expected derived total, got %#v", usage)
		}
	})

	t.Run("should ignore malformed token payloads", func(t *testing.T) {
		msg := &rpcMessage{Data: []byte(`{"tokens":"invalid"}`)}
		if usage := extractUsage(msg); usage != nil {
			t.Fatalf("expected nil usage, got %#v", usage)
		}
	})

	t.Run("should ignore invalid json payloads", func(t *testing.T) {
		msg := &rpcMessage{Data: []byte(`not-json`)}
		if usage := extractUsage(msg); usage != nil {
			t.Fatalf("expected nil usage, got %#v", usage)
		}
	})

	t.Run("should return nil when all token counts are zero", func(t *testing.T) {
		msg := &rpcMessage{Data: []byte(`{"tokens":{"input":0,"output":0,"total":0}}`)}
		if usage := extractUsage(msg); usage != nil {
			t.Fatalf("expected nil usage, got %#v", usage)
		}
	})
}

func TestShouldCoverTextAndErrorExtractors(t *testing.T) {
	t.Run("should extract assistant text from every supported raw layout", func(t *testing.T) {
		tests := []struct {
			name string
			raw  json.RawMessage
			want string
		}{
			{name: "direct string", raw: json.RawMessage(`"hello"`), want: "hello"},
			{name: "payload envelope text", raw: json.RawMessage(`{"text":"hello"}`), want: "hello"},
			{name: "payload envelope message", raw: json.RawMessage(`{"message":{"role":"assistant","content":"hello"}}`), want: "hello"},
			{name: "payload envelope messages", raw: json.RawMessage(`{"messages":[{"role":"user","content":"skip"},{"role":"assistant","content":"hello"}]}`), want: "hello"},
			{name: "assistant object", raw: json.RawMessage(`{"role":"assistant","content":[{"type":"text","text":"hello"}]}`), want: "hello"},
			{name: "non assistant object", raw: json.RawMessage(`{"role":"user","content":"hello"}`), want: ""},
			{name: "invalid raw messages fallback", raw: json.RawMessage(`[{"role":"assistant","content":"hello"}]`), want: "hello"},
			{name: "empty raw", raw: nil, want: ""},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				if got := extractAssistantTextFromRaw(tt.raw); got != tt.want {
					t.Fatalf("got %q, want %q", got, tt.want)
				}
			})
		}
	})

	t.Run("should extract agent errors from every supported raw layout", func(t *testing.T) {
		tests := []struct {
			name string
			raw  json.RawMessage
			want string
		}{
			{name: "direct string", raw: json.RawMessage(`"boom"`), want: "boom"},
			{name: "payload envelope error", raw: json.RawMessage(`{"error":"boom"}`), want: "boom"},
			{name: "payload envelope message", raw: json.RawMessage(`{"message":"boom"}`), want: "boom"},
			{name: "payload envelope messages", raw: json.RawMessage(`{"messages":[{"role":"assistant","errorMessage":"boom","stopReason":"error"}]}`), want: "boom"},
			{name: "assistant object", raw: json.RawMessage(`{"role":"assistant","errorMessage":"boom","stopReason":"error"}`), want: "boom"},
			{name: "assistant object with stop_reason", raw: json.RawMessage(`{"role":"assistant","error":"boom","stop_reason":"error"}`), want: "boom"},
			{name: "non assistant object", raw: json.RawMessage(`{"role":"user","errorMessage":"boom"}`), want: ""},
			{name: "invalid raw messages fallback", raw: json.RawMessage(`[{"role":"assistant","errorMessage":"boom","stopReason":"error"}]`), want: "boom"},
			{name: "empty raw", raw: nil, want: ""},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				if got := extractAgentErrorFromRaw(tt.raw); got != tt.want {
					t.Fatalf("got %q, want %q", got, tt.want)
				}
			})
		}
	})

	t.Run("should extract message text and content text variants", func(t *testing.T) {
		if got := messageText(&rpcMessageObj{}); got != "" {
			t.Fatalf("expected empty message text, got %q", got)
		}

		tests := []struct {
			name string
			raw  json.RawMessage
			want string
		}{
			{name: "string", raw: json.RawMessage(`"hello"`), want: "hello"},
			{name: "array of strings", raw: json.RawMessage(`["he","llo"]`), want: "hello"},
			{name: "text item", raw: json.RawMessage(`[{"type":"text","text":"hello"}]`), want: "hello"},
			{name: "typed item fallback", raw: json.RawMessage(`{"type":"image","text":"hello"}`), want: "hello"},
			{name: "text only object", raw: json.RawMessage(`{"text":"hello"}`), want: "hello"},
			{name: "invalid", raw: json.RawMessage(`not-json`), want: ""},
			{name: "empty", raw: nil, want: ""},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				if got := contentText(tt.raw); got != tt.want {
					t.Fatalf("got %q, want %q", got, tt.want)
				}
			})
		}
	})
}

func TestShouldCoverResponseFormattingAndMetadataHelpers(t *testing.T) {
	t.Run("should build response errors from message, data message, and generic fallbacks", func(t *testing.T) {
		tests := []struct {
			name string
			msg  *rpcMessage
			want string
		}{
			{name: "message string", msg: &rpcMessage{Command: "prompt", Message: json.RawMessage(`"rejected via message"`)}, want: "pi rpc prompt failed: rejected via message"},
			{name: "data message", msg: &rpcMessage{Command: "stats", Data: json.RawMessage(`{"message":"unavailable"}`)}, want: "pi rpc stats failed: unavailable"},
			{name: "data error", msg: &rpcMessage{Command: "stats", Data: json.RawMessage(`{"error":"unavailable"}`)}, want: "pi rpc stats failed: unavailable"},
			{name: "generic", msg: &rpcMessage{Command: "stats", Data: json.RawMessage(`not-json`)}, want: "pi rpc stats failed"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				err := responseError(tt.msg)
				if err == nil || err.Error() != tt.want {
					t.Fatalf("got %v, want %v", err, tt.want)
				}
			})
		}
	})

	t.Run("should convert rpc messages into metadata maps", func(t *testing.T) {
		if got := msgToMap(nil); got != nil {
			t.Fatalf("expected nil map, got %#v", got)
		}
		msg := &rpcMessage{
			Type:     "response",
			ID:       "id-1",
			Command:  "prompt",
			Success:  true,
			Error:    "boom",
			Data:     json.RawMessage(`{"text":"hello"}`),
			Message:  json.RawMessage(`{"role":"assistant","content":"hi"}`),
			Messages: json.RawMessage(`[{"role":"assistant","content":"bye"}]`),
		}
		got := msgToMap(msg)
		if got["type"] != "response" || got["id"] != "id-1" || got["command"] != "prompt" || got["success"] != true || got["error"] != "boom" {
			t.Fatalf("unexpected metadata fields: %#v", got)
		}
		if got["data"].(map[string]any)["text"] != "hello" {
			t.Fatalf("unexpected data payload: %#v", got["data"])
		}
		if got["message"].(map[string]any)["role"] != "assistant" {
			t.Fatalf("unexpected message payload: %#v", got["message"])
		}
		if got["messages"].([]any)[0].(map[string]any)["content"] != "bye" {
			t.Fatalf("unexpected messages payload: %#v", got["messages"])
		}
	})

	t.Run("should build retry prompts and fall back when the schema cannot be marshaled", func(t *testing.T) {
		schema := map[string]any{
			"type": "object",
			"bad":  make(chan int),
		}
		prompt := buildStructuredOutputRetryPrompt(schema, errors.New("missing summary"), 2, 5)
		if !strings.Contains(prompt, "Requested JSON schema:") || !strings.Contains(prompt, "{}") || !strings.Contains(prompt, "Retry attempt 2 of 5") {
			t.Fatalf("unexpected retry prompt: %q", prompt)
		}
	})

	t.Run("should preserve short output and truncate long output", func(t *testing.T) {
		if got := truncateOutput("short"); got != "short" {
			t.Fatalf("unexpected short truncation: %q", got)
		}
		long := strings.Repeat("x", maxErrorOutputBytes+1)
		got := truncateOutput(long)
		if !strings.HasSuffix(got, "...(truncated)") {
			t.Fatalf("expected truncation suffix, got %q", got)
		}
		if len(got) <= maxErrorOutputBytes {
			t.Fatalf("expected truncated string to exceed max prefix length, got %d", len(got))
		}
	})

	t.Run("should return false for unrecognized envBool values", func(t *testing.T) {
		t.Setenv("TEST_ENV_BOOL", "maybe")
		if envBool("TEST_ENV_BOOL") {
			t.Fatal("expected false")
		}
	})
}
