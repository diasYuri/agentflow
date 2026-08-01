package toolfabric

import (
	"encoding/json"
	"strings"
)

func MaskResult(result Result) Result {
	if len(result.Payload) == 0 {
		result.Masked = true
		return result
	}
	var value any
	if json.Unmarshal(result.Payload, &value) != nil {
		return result
	}
	masked, _ := json.Marshal(maskValue(value, false))
	result.Payload = masked
	result.Masked = true
	return result
}

func maskValue(value any, sensitive bool) any {
	if sensitive {
		return "[REDACTED]"
	}
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			out[key] = maskValue(item, sensitiveKey(key))
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = maskValue(item, false)
		}
		return out
	default:
		return value
	}
}

func sensitiveKey(key string) bool {
	key = strings.ToLower(key)
	key = strings.NewReplacer("-", "", "_", "", " ", "").Replace(key)
	return strings.Contains(key, "secret") || strings.Contains(key, "token") || strings.Contains(key, "password") || strings.Contains(key, "apikey") || key == "authorization"
}
