package toolfabric

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMaskResultRedactsCommonAPIKeySpellings(t *testing.T) {
	result := MaskResult(Result{Payload: json.RawMessage(`{"apiKey":"private","api_key":"private","api-key":"private","value":"ok"}`)})
	if !result.Masked || strings.Contains(string(result.Payload), "private") {
		t.Fatalf("masked result = %s", result.Payload)
	}
	for _, key := range []string{"apiKey", "api_key", "api-key"} {
		if !strings.Contains(string(result.Payload), `"`+key+`":"[REDACTED]"`) {
			t.Fatalf("result did not redact %q: %s", key, result.Payload)
		}
	}
}
