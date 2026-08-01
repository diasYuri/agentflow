package ports

import (
	"context"

	"github.com/diasYuri/agentflow/internal/core/resource"
)

type ResourceRepository interface {
	ListResources(ctx context.Context, owner resource.Owner, kind resource.Kind) ([]resource.Resource, error)
}
