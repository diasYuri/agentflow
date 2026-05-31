package schedules

import (
	"strings"
	"testing"
)

func TestNewIDHasCorrectPrefix(t *testing.T) {
	id := NewID()
	if !strings.HasPrefix(id, "schedule-") {
		t.Errorf("NewID() = %q, expected prefix schedule-", id)
	}
}

func TestNewIDContainsTimestampAndSuffix(t *testing.T) {
	id := NewID()
	parts := strings.Split(id, "-")
	if len(parts) != 3 {
		t.Errorf("NewID() = %q, expected 3 parts separated by -", id)
	}
	if len(parts[1]) != 15 { // YYYYMMDDTHHMMSS
		t.Errorf("timestamp part = %q, expected 15 chars", parts[1])
	}
	if len(parts[2]) != 6 { // random suffix
		t.Errorf("suffix part = %q, expected 6 chars", parts[2])
	}
}
