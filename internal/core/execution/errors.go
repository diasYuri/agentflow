package execution

import "errors"

var (
	ErrNotFound          = errors.New("execution not found")
	ErrLeaseLost         = errors.New("execution lease lost")
	ErrCapacityExhausted = errors.New("execution capacity exhausted")
	ErrInvalidTransition = errors.New("invalid execution transition")
)
