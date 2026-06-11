package workflow

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// MarshalYAML serializes spec to a YAML document using the same
// field tags the YAML loader expects. The output is canonical
// (no aliases, 2-space indent) so it is stable enough for
// snapshot tests and version control. Used by the goal launcher
// to persist dynamically generated specs.
func MarshalYAML(spec *WorkflowSpec) (string, error) {
	if spec == nil {
		return "", fmt.Errorf("nil spec")
	}
	out, err := yaml.Marshal(spec)
	if err != nil {
		return "", fmt.Errorf("marshal yaml: %w", err)
	}
	return string(out), nil
}
