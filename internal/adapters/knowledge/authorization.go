package knowledge

import (
	"context"

	coreknowledge "github.com/diasYuri/agentflow/internal/core/knowledge"
	"github.com/diasYuri/agentflow/internal/core/maestro"
)

type AllowAllAuthorizer struct{}

func (AllowAllAuthorizer) AuthorizeKnowledge(context.Context, maestro.Actor, coreknowledge.Item) error {
	return nil
}

func (AllowAllAuthorizer) AuthorizeSkill(context.Context, maestro.Actor, coreknowledge.Skill) error {
	return nil
}
