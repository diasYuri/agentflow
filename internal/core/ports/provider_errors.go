package ports

import (
	"errors"
	"fmt"
)

// ProviderErrorKind classifies the way a provider call failed so that the
// resilience policy can route it (restart vs. fail vs. pause vs. fallback).
type ProviderErrorKind string

const (
	// ProviderErrorUnknown is the default for untyped errors.
	ProviderErrorUnknown ProviderErrorKind = "unknown"
	// ProviderErrorProcessExited means the provider subprocess returned a
	// non-zero exit code (or exited cleanly without producing a result).
	ProviderErrorProcessExited ProviderErrorKind = "process_exited"
	// ProviderErrorProcessSpawnFailed means the provider subprocess could
	// not be launched (binary missing, permission denied, etc.).
	ProviderErrorProcessSpawnFailed ProviderErrorKind = "process_spawn_failed"
	// ProviderErrorHung means the provider subprocess died silently after
	// the watchdog detected the PID was gone. The PID-watching supervisor
	// is the only path that surfaces this kind.
	ProviderErrorHung ProviderErrorKind = "hung"
	// ProviderErrorProtocolError means the provider returned a malformed
	// response (bad JSON, missing fields, schema mismatch, etc.).
	ProviderErrorProtocolError ProviderErrorKind = "protocol_error"
	// ProviderErrorValidationFailed means the provider response did not
	// satisfy the declared output schema.
	ProviderErrorValidationFailed ProviderErrorKind = "validation_failed"
	// ProviderErrorInternal is a non-recoverable adapter-level error.
	ProviderErrorInternal ProviderErrorKind = "internal_error"
	// ProviderErrorCancelled means the surrounding context was cancelled
	// (typically a user-driven run cancel). The PID is intentionally
	// killed in this path.
	ProviderErrorCancelled ProviderErrorKind = "cancelled"
)

// ProviderError is a typed error returned by AgentProvider implementations.
// Adapters wrap every non-success return with ProviderError so that the
// runtime can distinguish process-level death from validation errors from
// protocol failures.
type ProviderError struct {
	Kind    ProviderErrorKind
	Provider string
	Wrapped error
	// Stderr is the captured tail of the provider stderr at the moment of
	// the failure. Optional; empty if the adapter could not capture it.
	Stderr string
}

func (e *ProviderError) Error() string {
	if e.Wrapped != nil {
		return fmt.Sprintf("agent provider %q: %s: %v", e.Provider, e.Kind, e.Wrapped)
	}
	return fmt.Sprintf("agent provider %q: %s", e.Provider, e.Kind)
}

func (e *ProviderError) Unwrap() error { return e.Wrapped }

// NewProviderError wraps err with the given kind and provider name.
func NewProviderError(kind ProviderErrorKind, provider string, err error) *ProviderError {
	return &ProviderError{Kind: kind, Provider: provider, Wrapped: err}
}

// AsProviderError returns the ProviderError in err's chain, or nil.
func AsProviderError(err error) *ProviderError {
	if err == nil {
		return nil
	}
	var pe *ProviderError
	if errors.As(err, &pe) {
		return pe
	}
	return nil
}

// IsProcessDeath reports whether the error indicates the provider subprocess
// died (process_exited or hung).
func IsProcessDeath(err error) bool {
	pe := AsProviderError(err)
	if pe == nil {
		return false
	}
	return pe.Kind == ProviderErrorProcessExited || pe.Kind == ProviderErrorHung
}
