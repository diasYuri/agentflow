package agentv2

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

type retryable interface {
	error
	Retryable() bool
}

type RetryableError struct {
	Err         error
	RetryableOk bool
}

func (e *RetryableError) Error() string {
	if e == nil || e.Err == nil {
		return "retryable error"
	}
	return e.Err.Error()
}

func (e *RetryableError) Unwrap() error { return e.Err }

func (e *RetryableError) Retryable() bool { return e != nil && e.RetryableOk }

func NewRetryableError(err error) error {
	if err == nil {
		return nil
	}
	return &RetryableError{Err: err, RetryableOk: true}
}

func NewNonRetryableError(err error) error {
	if err == nil {
		return nil
	}
	return &RetryableError{Err: err, RetryableOk: false}
}

func IsRetryable(err error) bool {
	if err == nil {
		return false
	}
	var r retryable
	if errors.As(err, &r) {
		return r.Retryable()
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{
		"rate limit",
		"too many requests",
		"context length",
		"token limit",
		"max token",
		"exceeded",
		"temporarily unavailable",
		"timeout",
		"timed out",
		"connection reset",
		"connection refused",
		"eagain",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

func EventForError(provider string, kind Kind, err error) Event {
	if err == nil {
		return Event{Time: time.Now().UTC(), Provider: provider, Kind: kind}
	}
	return Event{
		Time:      time.Now().UTC(),
		Provider:  provider,
		Kind:      kind,
		Message:   err.Error(),
		Retryable: IsRetryable(err),
	}
}

func sessionError(provider string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", provider, err)
}
