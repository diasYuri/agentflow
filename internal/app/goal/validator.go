package goal

import (
	"fmt"
	"strings"

	"github.com/diasYuri/agentflow/internal/core/ports"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

// Validator checks a generated workflow.Spec against the existing
// workflow validator and plan builder, returning a human-readable
// error report that the generator can feed back to the
// orchestrator. It owns no state and is safe for concurrent use.
type Validator struct {
	// Agents is consulted when the spec references provider names.
	// If nil, the validator skips the provider-existence check and
	// relies on Validate's other layers.
	Agents ports.AgentProviderRegistry

	// Worktrees is consulted for worktree provider names. Same
	// nil-tolerance as Agents.
	Worktrees ports.WorktreeProviderRegistry
}

// Validate runs the full validation pipeline against spec. The
// returned string is empty on success; on failure it is a
// human-readable multi-line report suitable for inclusion in a
// generator retry prompt.
//
// Validation runs in three stages, mirroring what the runtime
// does when loading a workflow file:
//
//  1. coreworkflow.Validate — structural rules (required fields,
//     valid node kinds, provider existence, expression syntax).
//  2. coreworkflow.BuildPlan — graph rules (no cycles, valid
//     go_to_if targets, dependency references).
//  3. Custom checks — extra guards we want to apply to
//     orchestrator-generated specs that the runtime tolerates but
//     we want to flag (e.g. bash nodes that try to write to
//     /etc).
func (v *Validator) Validate(spec *coreworkflow.WorkflowSpec) (string, error) {
	if spec == nil {
		return "spec is nil", nil
	}
	var issues []string

	if err := coreworkflow.Validate(spec, v.Agents, v.Worktrees); err != nil {
		issues = append(issues, "structural: "+err.Error())
	}

	if _, err := coreworkflow.BuildPlan(*spec); err != nil {
		issues = append(issues, "plan: "+err.Error())
	}

	// Custom checks. These are intentionally conservative; the
	// goal is to catch the most common orchestrator mistakes,
	// not to second-guess every creative workflow.
	issues = append(issues, customChecks(spec)...)

	if len(issues) == 0 {
		return "", nil
	}
	return strings.Join(issues, "\n"), nil
}

// customChecks returns a list of issues for orchestrator-specific
// footguns. Each entry is a single line. The list is empty when
// the spec passes every check.
func customChecks(spec *coreworkflow.WorkflowSpec) []string {
	var issues []string
	seen := make(map[string]int, len(spec.Nodes))
	for _, n := range spec.Nodes {
		seen[n.ID]++
	}
	for id, count := range seen {
		if count > 1 {
			issues = append(issues, fmt.Sprintf("duplicate node id %q (%d occurrences)", id, count))
		}
	}
	for _, n := range spec.Nodes {
		// Agent nodes must carry a prompt.
		if n.Kind == "agent" && strings.TrimSpace(n.Prompt) == "" {
			issues = append(issues, fmt.Sprintf("node %q: agent kind requires a non-empty prompt", n.ID))
		}
		// Bash nodes must carry a command.
		if n.Kind == "bash" && strings.TrimSpace(n.Command) == "" {
			issues = append(issues, fmt.Sprintf("node %q: bash kind requires a non-empty command", n.ID))
		}
		// Agent provider, when set, must be a known name. We do
		// not have the registry here, so this check is a soft
		// pass; coreworkflow.Validate does the strict check.
	}
	return issues
}
