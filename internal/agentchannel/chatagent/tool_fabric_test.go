package chatagent

import "testing"

func TestLegacyToolCatalogProvidesDescriptorForEveryCurrentTool(t *testing.T) {
	descriptors, executor, err := LegacyToolCatalog(&ToolEnvironment{})
	if err != nil {
		t.Fatal(err)
	}
	if executor == nil || len(descriptors) != len(BuildTools(&ToolEnvironment{})) {
		t.Fatalf("unexpected legacy tool catalog: %#v", descriptors)
	}
	for _, descriptor := range descriptors {
		if descriptor.Name == "agentflow.run_workflow" && descriptor.Risk != "high" {
			t.Fatalf("run workflow must retain high risk: %#v", descriptor)
		}
	}
}
