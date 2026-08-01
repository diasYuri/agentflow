package chatagent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	coretool "github.com/diasYuri/agentflow/internal/core/toolfabric"
)

type LegacyToolExecutor struct {
	tools map[string]Tool
}

func LegacyToolCatalog(env *ToolEnvironment) ([]coretool.Descriptor, *LegacyToolExecutor, error) {
	tools := BuildTools(env)
	descriptors := make([]coretool.Descriptor, 0, len(tools))
	executor := &LegacyToolExecutor{tools: make(map[string]Tool, len(tools))}
	for _, tool := range tools {
		descriptor := legacyToolDescriptor(tool)
		if err := descriptor.Validate(); err != nil {
			return nil, nil, err
		}
		descriptors = append(descriptors, descriptor)
		executor.tools[tool.Name] = WithRecorder(env, tool)
	}
	return descriptors, executor, nil
}

func (e *LegacyToolExecutor) ExecuteTool(ctx context.Context, descriptor coretool.Descriptor, invocation coretool.Invocation, _ coretool.SecretGrant) (coretool.Result, error) {
	if e == nil {
		return coretool.Result{}, fmt.Errorf("legacy tool executor is not configured")
	}
	tool, ok := e.tools[descriptor.Name]
	if !ok {
		return coretool.Result{}, fmt.Errorf("legacy tool %q is unavailable", descriptor.Name)
	}
	result, err := tool.Invoke(ctx, invocation.Input)
	if err != nil {
		return coretool.Result{}, err
	}
	payload, err := json.Marshal(result)
	if err != nil {
		return coretool.Result{}, fmt.Errorf("encode legacy tool result: %w", err)
	}
	return coretool.Result{Payload: payload}, nil
}

func legacyToolDescriptor(tool Tool) coretool.Descriptor {
	sideEffect, risk := coretool.SideEffectNone, coretool.RiskRead
	if strings.Contains(tool.Name, "schedule_") {
		sideEffect, risk = coretool.SideEffectExternal, coretool.RiskModerate
	}
	if tool.Name == "agentflow.run_workflow" {
		sideEffect, risk = coretool.SideEffectExternal, coretool.RiskHigh
	}
	return coretool.Descriptor{
		Name: tool.Name, Version: "1", Description: tool.Description, InputSchema: tool.Parameters,
		Capability: tool.Name, SideEffect: sideEffect, Scope: coretool.ScopeSession, Risk: risk,
		Idempotent: sideEffect == coretool.SideEffectNone,
	}
}
