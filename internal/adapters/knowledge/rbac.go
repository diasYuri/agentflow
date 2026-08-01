package knowledge

import (
	"context"
	"fmt"
	"os"

	coreknowledge "github.com/diasYuri/agentflow/internal/core/knowledge"
	"github.com/diasYuri/agentflow/internal/core/maestro"
	"github.com/diasYuri/agentflow/internal/core/ports"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type RBACAuthorizer struct {
	store     ports.KnowledgeMembershipStore
	principal func() string
}

func NewRBACAuthorizer(store ports.KnowledgeMembershipStore, principal func() string) (*RBACAuthorizer, error) {
	if store == nil {
		return nil, fmt.Errorf("knowledge membership store is required")
	}
	if principal == nil {
		principal = LocalPrincipal
	}
	return &RBACAuthorizer{store: store, principal: principal}, nil
}

func LocalPrincipal() string { return fmt.Sprintf("local:%d", os.Getuid()) }

func (a *RBACAuthorizer) AuthorizeKnowledge(ctx context.Context, actor maestro.Actor, item coreknowledge.Item) error {
	return a.authorize(ctx, actor, item.Scope, readRole(item.Classification))
}

func (a *RBACAuthorizer) AuthorizeSkill(ctx context.Context, actor maestro.Actor, skill coreknowledge.Skill) error {
	return a.authorize(ctx, actor, skill.Scope, readRole(skill.Classification))
}

func (a *RBACAuthorizer) AuthorizeKnowledgeWrite(ctx context.Context, actor maestro.Actor, item coreknowledge.Item) error {
	if actor.ID == item.Owner.ID && actor.Kind == item.Owner.Kind {
		return a.authorize(ctx, actor, item.Scope, coreknowledge.RoleEditor)
	}
	return a.authorize(ctx, actor, item.Scope, coreknowledge.RoleOwner)
}

func (a *RBACAuthorizer) AuthorizeSkillWrite(ctx context.Context, actor maestro.Actor, skill coreknowledge.Skill) error {
	if actor.ID == skill.Author.ID && actor.Kind == skill.Author.Kind {
		return a.authorize(ctx, actor, skill.Scope, coreknowledge.RoleEditor)
	}
	return a.authorize(ctx, actor, skill.Scope, coreknowledge.RoleOwner)
}

func (a *RBACAuthorizer) AuthorizeSkillReview(ctx context.Context, actor maestro.Actor, skill coreknowledge.Skill) error {
	return a.authorize(ctx, actor, skill.Scope, coreknowledge.RoleReviewer)
}

func (a *RBACAuthorizer) AuthorizeKnowledgeMembership(ctx context.Context, actor maestro.Actor, scope coreworkspace.Context) error {
	return a.authorize(ctx, actor, scope, coreknowledge.RoleOwner)
}

func (a *RBACAuthorizer) authorize(ctx context.Context, actor maestro.Actor, scope coreworkspace.Context, required coreknowledge.Role) error {
	if err := actor.Validate(); err != nil {
		return err
	}
	scope = scope.Normalize()
	roles, err := a.store.ListKnowledgeRoles(ctx, scope)
	if err != nil {
		return err
	}
	if scope.ProjectID != "" {
		workspaceRoles, workspaceErr := a.store.ListKnowledgeRoles(ctx, coreworkspace.Context{WorkspaceID: scope.WorkspaceID})
		if workspaceErr != nil {
			return workspaceErr
		}
		roles = append(roles, workspaceRoles...)
	}
	if len(roles) == 0 && actor.ID == a.principal() {
		if err := a.store.GrantKnowledgeRole(ctx, coreknowledge.Membership{Scope: scope, Principal: actor.ID, Role: coreknowledge.RoleOwner}); err != nil {
			return err
		}
		return nil
	}
	role := coreknowledge.Role("")
	for _, membership := range roles {
		if membership.Principal == actor.ID && rank(membership.Role) > rank(role) {
			role = membership.Role
		}
	}
	if rank(role) < rank(required) {
		return coreknowledge.ErrForbidden
	}
	return nil
}

func readRole(classification coreknowledge.Classification) coreknowledge.Role {
	switch classification {
	case coreknowledge.ClassificationConfidential:
		return coreknowledge.RoleEditor
	case coreknowledge.ClassificationRestricted:
		return coreknowledge.RoleOwner
	default:
		return coreknowledge.RoleReader
	}
}

func rank(role coreknowledge.Role) int {
	switch role {
	case coreknowledge.RoleOwner:
		return 4
	case coreknowledge.RoleReviewer:
		return 3
	case coreknowledge.RoleEditor:
		return 2
	case coreknowledge.RoleReader:
		return 1
	default:
		return 0
	}
}
