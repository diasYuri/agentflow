package provider

import (
	"context"
	"encoding/json"
	"fmt"

	appfabric "github.com/diasYuri/agentflow/internal/app/toolfabric"
	coretool "github.com/diasYuri/agentflow/internal/core/toolfabric"
)

type NativeDescriptor struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters"`
}

type NativeRequest struct {
	Name          string          `json:"name"`
	Arguments     json.RawMessage `json:"arguments"`
	CallID        string          `json:"call_id"`
	ApprovalID    string          `json:"approval_id,omitempty"`
	EstimatedCost int64           `json:"estimated_cost,omitempty"`
}

type Adapter struct{ Gateway *appfabric.Gateway }

func Describe(descriptors []coretool.Descriptor) ([]NativeDescriptor, error) {
	result := make([]NativeDescriptor, 0, len(descriptors))
	for _, descriptor := range descriptors {
		if err := descriptor.Validate(); err != nil {
			return nil, err
		}
		result = append(result, NativeDescriptor{Name: descriptor.Name, Description: descriptor.Description, Parameters: descriptor.InputSchema})
	}
	return result, nil
}

func (a Adapter) Invoke(ctx context.Context, policy coretool.PolicyContext, request NativeRequest) (coretool.Invocation, error) {
	if a.Gateway == nil {
		return coretool.Invocation{}, fmt.Errorf("tool gateway is required")
	}
	return a.Gateway.Invoke(ctx, coretool.Request{Context: policy, Tool: request.Name, Input: request.Arguments, IdempotencyKey: request.CallID, ApprovalID: request.ApprovalID, EstimatedCost: request.EstimatedCost})
}
