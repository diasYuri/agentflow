package workflow

import "fmt"

func ResolveInputs(spec WorkflowSpec, provided map[string]any) (map[string]any, error) {
	resolved := map[string]any{}
	for name, input := range spec.Inputs {
		value, ok := provided[name]
		if !ok {
			value = input.Default
		}
		if value == nil && input.Required {
			return nil, fmt.Errorf("input %q is required", name)
		}
		if value != nil {
			resolved[name] = value
		}
	}
	for name, value := range provided {
		if _, declared := spec.Inputs[name]; !declared {
			resolved[name] = value
		}
	}
	return resolved, nil
}
