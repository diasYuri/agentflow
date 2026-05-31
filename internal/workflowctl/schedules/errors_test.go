package schedules

import (
	"errors"
	"strings"
	"testing"
)

func TestJoinErrorsReturnsNilForEmptySlice(t *testing.T) {
	if err := JoinErrors(nil); err != nil {
		t.Errorf("JoinErrors(nil) = %v", err)
	}
}

func TestJoinErrorsReturnsSingleError(t *testing.T) {
	original := errors.New("boom")
	joined := JoinErrors([]error{original})
	if joined != original {
		t.Error("expected same error for single item")
	}
}

func TestJoinErrorsJoinsMultipleErrors(t *testing.T) {
	err1 := errors.New("first")
	err2 := errors.New("second")
	joined := JoinErrors([]error{err1, err2})
	msg := joined.Error()
	if !strings.Contains(msg, "first") || !strings.Contains(msg, "second") {
		t.Errorf("JoinErrors = %q", msg)
	}
}
