package schedules

import (
	"strings"
	"testing"
)

func TestLockPathContainsAgentflow(t *testing.T) {
	path, err := LockPath()
	if err != nil {
		t.Fatalf("LockPath() = %v", err)
	}
	if !strings.Contains(path, ".agentflow") {
		t.Errorf("LockPath() = %q, expected .agentflow", path)
	}
	if !strings.Contains(path, "schedule.lock") {
		t.Errorf("LockPath() = %q, expected schedule.lock", path)
	}
}

func TestAcquireLockReturnsFile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f, err := AcquireLock()
	if err != nil {
		t.Fatalf("AcquireLock() = %v", err)
	}
	defer f.Close()
	if f == nil {
		t.Error("expected non-nil file")
	}
}
