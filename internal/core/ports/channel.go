package ports

import (
	"context"

	corechannel "github.com/diasYuri/agentflow/internal/core/channel"
)

type ChannelIdentityMappingRepository interface {
	CreateChannelIdentityMapping(context.Context, corechannel.IdentityMapping) error
	ListChannelIdentityMappings(context.Context, string) ([]corechannel.IdentityMapping, error)
	ResolveChannelIdentityMapping(context.Context, string, string, string) (corechannel.IdentityMapping, error)
	RevokeChannelIdentityMapping(context.Context, string) error
}
