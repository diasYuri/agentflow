package schedules

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// AcquireLock obtains an exclusive non-blocking file lock. The caller must
// close the returned file to release the lock.
func AcquireLock() (*os.File, error) {
	lockPath, err := LockPath()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("another schedule tick is already running")
	}
	return file, nil
}

// LockPath returns the filesystem path used for the schedule lock file.
func LockPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(home) == "" {
		home = "."
	}
	return filepath.Join(home, ".agentflow", "schedule.lock"), nil
}
