package agentv2

import (
	"errors"
	"testing"
)

func TestMemorySessionStoreCopiesSession(t *testing.T) {
	store := NewMemorySessionStore()
	session := Session{ID: "s1", Provider: "claude", Metadata: map[string]any{"a": 1}}
	store.Save(session)

	got, ok := store.Get("s1")
	if !ok {
		t.Fatalf("expected session")
	}
	got.Metadata["a"] = 2

	again, ok := store.Get("s1")
	if !ok {
		t.Fatalf("expected session on second read")
	}
	if again.Metadata["a"].(int) != 1 {
		t.Fatalf("expected cloned metadata, got %#v", again.Metadata)
	}
}

func TestIsRetryable(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "retry wrapper", err: NewRetryableError(errors.New("boom")), want: true},
		{name: "rate limit", err: errors.New("rate limit exceeded"), want: true},
		{name: "hard error", err: errors.New("syntax error"), want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsRetryable(tt.err); got != tt.want {
				t.Fatalf("IsRetryable() = %v, want %v", got, tt.want)
			}
		})
	}
}
