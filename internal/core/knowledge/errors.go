package knowledge

import "errors"

var (
	ErrNotFound          = errors.New("knowledge resource not found")
	ErrVersionConflict   = errors.New("knowledge version conflict")
	ErrIndexUnavailable  = errors.New("knowledge index unavailable")
	ErrSkillNotApproved  = errors.New("skill is not approved")
	ErrSkillAlreadyFinal = errors.New("skill is already revoked or archived")
	ErrForbidden         = errors.New("knowledge access is forbidden")
)
