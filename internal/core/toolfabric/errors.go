package toolfabric

import "errors"

var (
	ErrDescriptorNotFound  = errors.New("tool descriptor not found")
	ErrInvocationNotFound  = errors.New("tool invocation not found")
	ErrPolicyNotApplicable = errors.New("tool policy is not applicable")
	ErrPolicyDenied        = errors.New("tool policy denied invocation")
	ErrApprovalRequired    = errors.New("tool approval is required")
	ErrApprovalExpired     = errors.New("tool approval expired")
	ErrApprovalAlreadyUsed = errors.New("tool approval already used")
	ErrGrantExpired        = errors.New("tool grant expired")
	ErrInvalidTransition   = errors.New("invalid tool invocation transition")
	ErrIncidentNotFound    = errors.New("tool incident not found")
)
