package maestro

import "errors"

var (
	ErrNotFound          = errors.New("maestro resource not found")
	ErrVersionConflict   = errors.New("maestro version conflict")
	ErrInvalidTransition = errors.New("invalid maestro transition")
)
