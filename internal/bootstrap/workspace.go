package bootstrap

import (
	workspaceadapter "github.com/diasYuri/agentflow/internal/adapters/workspace/local"
	workspaceapp "github.com/diasYuri/agentflow/internal/app/workspace"
)

func NewWorkspaceService(root string) (*workspaceapp.Service, error) {
	if root == "" {
		root = workspaceadapter.DefaultRoot()
	}
	return workspaceapp.NewService(workspaceadapter.New(root), nil)
}
