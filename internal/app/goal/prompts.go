package goal

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/diasYuri/agentflow/internal/core/run"
	runworkflow "github.com/diasYuri/agentflow/internal/core/runtime"
)

// This file holds the prompt templates for the resolver and
// generator. They are intentionally kept as plain string
// constants so they are easy to read, easy to log during tests,
// and easy to override via Request.System.
//
// The prompts are written in English regardless of the user's
// goal language — the orchestrator (pi v2 by default) understands
// English reliably and will respond in the user's language when
// the goal is in another language. Multilingual responses are
// not yet first-class; if you need to force a language, fork the
// system prompt.

// resolverSystemPrompt instructs the orchestrator to refine the
// goal through a multi-turn conversation. The key behaviors:
//
//   - Calar é melhor que perguntar. If the goal is clear enough
//     to plan against, output the <refined> block immediately.
//     Do not ask for clarifications on style, scope, or
//     conventions — only ask when you genuinely cannot proceed
//     without the answer.
//   - The orchestrator caps user-visible questions at one by
//     default. Beyond that, follow-up "questions" are silenced
//     and treated as a continue signal. If you find yourself
//     wanting to ask a second question, output the <refined>
//     block instead and let the user adjust the spec at
//     confirmation time.
//   - When the goal is clear, output a `<refined>` JSON block.
//   - Never generate a workflow spec in this phase — the
//     generator phase does that.
const resolverSystemPrompt = `You are the goal-refinement stage of the agentflow goal orchestrator.

The user typed a free-form goal. Your job is to UNDERSTAND and REFINE it until it is unambiguous enough to plan a workflow against.

Rules:
- SILENCE OVER QUESTIONS. If the goal is clear enough to plan against, output the <refined> block immediately on the first turn. Do not ask for clarifications on style, scope, or conventions. Only ask when you genuinely cannot proceed without the answer (e.g. the goal references a file or repo that does not exist on disk).
- Ask at most ONE clarifying question per turn, and prefer zero.
- Prefer concrete answers: file paths, function names, issue numbers, expected outputs.
- When the goal is clear enough, output a <refined>...</refined> block containing valid JSON with exactly these keys:
  - "title"  : short, kebab-case, e.g. "fix-gh-42-auth-bug"
  - "slug"   : same as title, lower-case, dashes only
  - "scope"  : one sentence describing what is in scope and what is not
  - "assumptions" : list of strings, one per assumption you made
  - "acceptance_criteria" : list of strings, the conditions under which the user will consider the goal complete
- After the <refined> block, write a one-paragraph "ready" summary the user can read.
- NEVER generate a workflow spec in this phase. That happens in the next phase.
- NEVER include tool calls, code edits, or shell commands. Just text.
- Be brief. Two short paragraphs is the right size for most turns.
- The user can type "cancel" or "stop" to abandon; honor that.

When you have enough information, output ONLY the <refined>...</refined> block and the "ready" paragraph. Do not ask another question.
`

// resolverFirstPrompt is the first user message that introduces
// the raw goal. The orchestrator treats it as the start of the
// refinement conversation.
func resolverFirstPrompt(goal string, inputs map[string]any) string {
	prompt := "Goal: " + goal + "\n\n"
	if len(inputs) > 0 {
		prompt += "Initial inputs:\n"
		for k, v := range inputs {
			prompt += "- " + k + " = " + stringifyForPrompt(v) + "\n"
		}
		prompt += "\n"
	}
	prompt += "If the goal is clear enough, output the <refined> block on this first turn. Ask at most one clarifying question, and only when you genuinely cannot proceed."
	return prompt
}

// generatorSystemPrompt instructs the orchestrator to emit a
// WorkflowSpec JSON document. It enumerates the available node
// kinds, providers, and the response format.
const generatorSystemPrompt = `You are the workflow-generation stage of the agentflow goal orchestrator.

The previous phase produced a refined goal. Your ONLY job now is to emit a single JSON object that conforms to the agentflow WorkflowSpec schema provided in the schema document.

Rules:
- Output ONLY the JSON object. No prose, no markdown, no backticks, no explanations.
- The JSON must be valid against the schema. Do not invent fields.
- Available node kinds: agent, bash, transform, extension, map, noop, approval.
- Available agent providers: codex, claude, pi, opencode. Pick the one that best fits each agent node.
- Prefer the fewest nodes that solve the problem. Three to six is typical.
- Use only realistic prompts (one or two paragraphs). Do not include secrets in prompts.
- When a step needs a non-trivial bash or extension command, prefer an agent node that can plan and execute the command interactively.
- The workflow must be self-contained: a downstream executor should be able to run it without further clarification.
- If a validator reply is included, treat its errors as a strict to-do list and fix the spec. Do NOT change the spec's intent.
`

// generatorFirstPrompt is the first user message to the
// generator, carrying the refined goal summary.
func generatorFirstPrompt(refinedJSON string) string {
	return "Refined goal summary (from the previous phase):\n\n" +
		refinedJSON +
		"\n\nEmit the workflow spec as a single JSON object. Output only the JSON."
}

// generatorRetryPrompt is appended to a follow-up turn after a
// failed validation. It feeds the validator's errors back to the
// orchestrator as a strict to-do list.
func generatorRetryPrompt(previousJSON, validationErrors string) string {
	return "Your previous spec failed validation. Errors:\n\n" +
		validationErrors +
		"\n\nPrevious spec (for reference):\n\n" +
		previousJSON +
		"\n\nFix every error and re-emit the workflow spec as a single JSON object. Output only the JSON."
}

// defaultMaxHealRounds is the package default for the healer's
// outer retry budget. It bounds the number of LLM-driven
// re-launches the orchestrator attempts when a run finishes in
// a non-success terminal state. Zero is treated as "use the
// default" by Request.MaxHealRounds; negative disables the
// healer entirely.
//
// 4 rounds: the LLM often needs 1-2 attempts to fix a
// template/syntax error plus 1-2 attempts to recover from a
// subsequent provider/env issue revealed by the relaunch. 2
// rounds was too tight — the user reported heal budget
// exhaustion when errors alternate (spec issue → codex hung).
const defaultMaxHealRounds = 4

// healerSystemPrompt instructs the orchestrator to act as a
// failure-aware spec repairman. The healer is invoked when a
// generated workflow run finished in a non-success terminal
// state (RunFailed, RunPaused, RunCancelled). The LLM is given
// the prior spec and a structured failure context and is
// expected to emit a corrected WorkflowSpec JSON.
//
// Key behaviors:
//
//   - If the failure is in the spec (bad node kind, missing
//     required input, wrong shell, broken when-clause, wrong
//     provider), change the spec and re-emit.
//   - If the failure is environmental (provider unhealthy,
//     worktree conflict), do NOT change the spec. Return the
//     prior spec unchanged with a `blockers` annotation
//     describing what is needed; the orchestrator's heal
//     dispatch will handle the non-spec path.
//   - Do not ask the user questions. If you cannot proceed
//     without input, output the spec with a `blockers` field
//     describing what is needed. The `blockers` field is
//     allowed because the schema is `additionalProperties: true`.
const healerSystemPrompt = `You are the self-heal stage of the agentflow goal orchestrator.

The previous workflow run finished in a non-success terminal state. You are given the prior spec (as YAML) and a structured failure context. Your job is to emit a CORRECTED workflow.WorkflowSpec JSON document following the same schema the generator uses.

Rules:
- The failure context includes a "heuristic" line and a "suggested_strategy" line that was pre-computed by the orchestrator. Treat the suggested_strategy as a strong hint, not an absolute rule.
- If suggested_strategy is "fix_spec": the failure is spec-side (bad node kind, missing required input, wrong shell, broken when-clause, wrong provider, missing depends_on edge, bash exit code != 0, etc.). Change the spec and re-emit a complete JSON object. The per_node failure details (command, working_dir, env, event_counts, recent_events) tell you what to fix.
- If heuristic is "template-side": the runtime's template evaluator failed on a path in the spec (e.g. ${artifacts.collect_changes.changes_summary.id} when changes_summary does not exist in the parent node's output). The error string in the per_node failure details shows the full path with a "^" marker pointing at the bad position. Open the parent node's actual output keys in the events (look at the per_node stdout/stderr) and either (a) change the template to reference a real key, (b) add the missing key to the parent node's output, or (c) remove the template if the referenced data is not available.
- If suggested_strategy is "return_with_blockers": the failure is environmental (provider process died repeatedly, agent circuit open, worktree conflict). Do NOT change the spec. Return the prior spec unchanged and add a top-level "blockers" annotation (a list of strings) copying the suggested_blockers from the failure context. The orchestrator's heal dispatch handles the non-spec path.
- If the failure is in the resume plumbing (the prior run paused because the user manually paused it, or because an approval is needed), return the prior spec unchanged with "blockers": ["manual intervention required"].
- Do not ask the user questions. If you cannot proceed without input, return the spec with a "blockers" field.

Output the corrected workflow spec as a single JSON object. Output only the JSON.`

// healerFirstPrompt assembles the first-turn message to the
// healer LLM. It inlines the prior spec YAML, a structured
// failure_context block, the refined goal summary as a
// refresher, and a directive that the orchestrator owns the
// resume plumbing. The LLM's job is to either fix the spec or
// return it with a blockers annotation.
func healerFirstPrompt(prior *HealContext) string {
	var b strings.Builder
	b.WriteString("Goal: ")
	b.WriteString(strings.TrimSpace(prior.Goal))
	b.WriteString("\n\n")

	if prior.PriorRefined != nil {
		b.WriteString("Refined summary:\n")
		b.WriteString(marshalRefinedSummaryForPrompt(prior.PriorRefined))
		b.WriteString("\n\n")
	}

	b.WriteString("Failure context:\n")
	b.WriteString(formatFailureContextWithPrior(prior.PriorRunResult, prior.PriorFailure))
	b.WriteString("\n\n")

	b.WriteString("Prior spec (YAML):\n```yaml\n")
	b.WriteString(prior.PriorSpecYAML)
	b.WriteString("\n```\n\n")

	if prior.PriorSpec != nil && prior.PriorSpec.Name != "" {
		b.WriteString("Prior spec name: ")
		b.WriteString(prior.PriorSpec.Name)
		b.WriteString("\n")
	}

	b.WriteString("\nResume plumbing: the orchestrator will set `resume_run_id` in code if a checkpoint is available, or start a fresh run otherwise. You do NOT need to set that field — just emit the corrected spec.\n")
	b.WriteString("\nOutput a single JSON object. Output only the JSON.")
	return b.String()
}

// healerRetryPrompt reuses generatorRetryPrompt verbatim —
// the LLM's prior output is already a full WorkflowSpec JSON,
// and the validator's error report is the same shape the
// generator sees.
func healerRetryPrompt(previousJSON, validationErrors string) string {
	return generatorRetryPrompt(previousJSON, validationErrors)
}

// marshalRefinedSummaryForPrompt renders a RefinedSummary as a
// short JSON-like block for inclusion in the healer prompt.
// The generator has a more involved marshalRefinedSummary that
// is the wire format; the healer wants a human-readable
// refresher, so a struct-tag-driven encoding is fine.
func marshalRefinedSummaryForPrompt(s *run.RefinedSummary) string {
	if s == nil {
		return "(none)"
	}
	b, err := json.MarshalIndent(map[string]any{
		"title":               s.Title,
		"slug":                s.Slug,
		"scope":               s.Scope,
		"assumptions":         s.Assumptions,
		"acceptance_criteria": s.AcceptanceCriteria,
	}, "", "  ")
	if err != nil {
		return "(unprintable)"
	}
	return string(b)
}

// formatFailureContext turns a RunResult into a short
// human-readable block suitable for a prompt. We intentionally
// keep this compact (cap ~4 KiB) because the LLM is more
// accurate on small focused contexts than on 50 KiB of raw
// node logs. The raw logs are still on disk at the run
// directory; the prompt only carries the structured summary.
func formatFailureContext(rr runworkflow.RunResult) string {
	var b strings.Builder
	b.WriteString("- run_status: ")
	b.WriteString(string(rr.Status))
	b.WriteString("\n")
	if rr.PauseReason != "" {
		b.WriteString("- pause_reason: ")
		b.WriteString(string(rr.PauseReason))
		b.WriteString("\n")
	}
	if rr.FailureReason != "" {
		b.WriteString("- failure_reason: ")
		b.WriteString(truncate(rr.FailureReason, 512))
		b.WriteString("\n")
	}
	if rr.Summary.FirstError != "" {
		b.WriteString("- first_error: ")
		b.WriteString(truncate(rr.Summary.FirstError, 512))
		b.WriteString("\n")
	}
	if rr.Summary.FailedNodes > 0 {
		fmt.Fprintf(&b, "- failed_nodes: %d\n", rr.Summary.FailedNodes)
	}
	if rr.Summary.Status != "" {
		fmt.Fprintf(&b, "- summary_status: %s\n", rr.Summary.Status)
	}
	if len(rr.Summary.Nodes) > 0 {
		b.WriteString("- per_node:\n")
		// Cap how much we inline: only failed/timeout/cancelled
		// nodes, and a hard per-node char cap.
		const perNodeCap = 4 * 1024
		emitted := 0
		for id, n := range rr.Summary.Nodes {
			if n.Status != run.NodeFailed && n.Status != run.NodeTimeout && n.Status != run.NodeCancelled {
				continue
			}
			fmt.Fprintf(&b, "  - %s: status=%s\n", id, n.Status)
			if n.Error != "" {
				fmt.Fprintf(&b, "    error: %s\n", truncate(n.Error, 1024))
			}
			if n.Stderr != "" {
				fmt.Fprintf(&b, "    stderr: %s\n", truncate(n.Stderr, 1024))
			}
			if n.ExitCode != nil {
				fmt.Fprintf(&b, "    exit_code: %d\n", *n.ExitCode)
			}
			if n.Attempts > 0 {
				fmt.Fprintf(&b, "    attempts: %d\n", n.Attempts)
			}
			emitted++
			if emitted >= 8 || b.Len() > perNodeCap {
				break
			}
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// formatFailureContextWithPrior is the entry point used by
// the heal prompt. It formats the legacy run-level summary
// (run_status, first_error, etc.) and, when available, the
// enriched PriorFailure snapshot (per-node command/prompt/
// working_dir/env, event counts, recent events, heuristics,
// suggested strategy/blockers). When PriorFailure is nil
// (events.jsonl missing or run did not fail), the function
// falls back to the legacy format.
func formatFailureContextWithPrior(rr runworkflow.RunResult, prior *PriorFailure) string {
	var b strings.Builder
	// Legacy top-level fields (preserved for backwards compat).
	if rr.Status != "" {
		fmt.Fprintf(&b, "- run_status: %s\n", rr.Status)
	}
	if rr.PauseReason != "" {
		fmt.Fprintf(&b, "- pause_reason: %s\n", rr.PauseReason)
	}
	if rr.FailureReason != "" {
		fmt.Fprintf(&b, "- failure_reason: %s\n", truncate(rr.FailureReason, 512))
	}
	if rr.Summary.FirstError != "" {
		fmt.Fprintf(&b, "- first_error: %s\n", truncate(rr.Summary.FirstError, 512))
	}
	if rr.Summary.FailedNodes > 0 {
		fmt.Fprintf(&b, "- failed_nodes: %d\n", rr.Summary.FailedNodes)
	}
	if rr.Summary.Status != "" {
		fmt.Fprintf(&b, "- summary_status: %s\n", rr.Summary.Status)
	}
	// Per-node summary, when PriorFailure is available.
	if prior != nil {
		if len(prior.Heuristics) > 0 {
			b.WriteString("- heuristic: ")
			b.WriteString(strings.Join(prior.Heuristics, "; "))
			b.WriteString("\n")
		}
		if prior.SuggestedStrategy != "" {
			fmt.Fprintf(&b, "- suggested_strategy: %s\n", prior.SuggestedStrategy)
		}
		if len(prior.SuggestedBlockers) > 0 {
			b.WriteString("- suggested_blockers:\n")
			for _, blk := range prior.SuggestedBlockers {
				fmt.Fprintf(&b, "  - %s\n", blk)
			}
		}
		if len(prior.FailedNodes) > 0 {
			b.WriteString("- failed_node_details:\n")
			for _, fn := range prior.FailedNodes {
				formatFailedNodeSummary(&b, fn)
			}
		}
	} else if len(rr.Summary.Nodes) > 0 {
		// Fallback: legacy per_node section from
		// summary only.
		b.WriteString("- per_node:\n")
		const perNodeCap = 4 * 1024
		emitted := 0
		for id, n := range rr.Summary.Nodes {
			if n.Status != run.NodeFailed && n.Status != run.NodeTimeout && n.Status != run.NodeCancelled {
				continue
			}
			fmt.Fprintf(&b, "  - %s: status=%s\n", id, n.Status)
			if n.Error != "" {
				fmt.Fprintf(&b, "    error: %s\n", truncate(n.Error, 1024))
			}
			if n.Stderr != "" {
				fmt.Fprintf(&b, "    stderr: %s\n", truncate(n.Stderr, 1024))
			}
			if n.ExitCode != nil {
				fmt.Fprintf(&b, "    exit_code: %d\n", *n.ExitCode)
			}
			if n.Attempts > 0 {
				fmt.Fprintf(&b, "    attempts: %d\n", n.Attempts)
			}
			emitted++
			if emitted >= 8 || b.Len() > perNodeCap {
				break
			}
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// formatFailedNodeSummary renders one entry of the
// `failed_node_details` block. Includes kind, provider,
// command, prompt, working_dir, env, event counts, and the
// last few events for the node. Sized to stay under
// ~6 KiB total for the whole failure context.
func formatFailedNodeSummary(b *strings.Builder, fn FailedNodeSummary) {
	fmt.Fprintf(b, "  - %s: kind=%s status=%s\n", fn.NodeID, fn.Kind, fn.Status)
	if fn.Provider != "" {
		fmt.Fprintf(b, "    provider: %s\n", fn.Provider)
	}
	if fn.Command != "" {
		fmt.Fprintf(b, "    command: %s\n", truncate(fn.Command, 512))
	}
	if fn.Prompt != "" {
		fmt.Fprintf(b, "    prompt: %s\n", truncate(fn.Prompt, 512))
	}
	if fn.WorkingDir != "" {
		fmt.Fprintf(b, "    working_dir: %s\n", fn.WorkingDir)
	}
	if len(fn.Env) > 0 {
		fmt.Fprintf(b, "    env: %s\n", truncate(formatEnvMap(fn.Env), 512))
	}
	if fn.Error != "" {
		fmt.Fprintf(b, "    error: %s\n", truncate(fn.Error, 1024))
	}
	if fn.Stderr != "" {
		fmt.Fprintf(b, "    stderr: %s\n", truncate(fn.Stderr, 1024))
	}
	if fn.ExitCode != nil {
		fmt.Fprintf(b, "    exit_code: %d\n", *fn.ExitCode)
	}
	if len(fn.EventCounts) > 0 {
		b.WriteString("    event_counts: ")
		// Inline count list: agent.process_restart=3, node.failed=1.
		keys := make([]string, 0, len(fn.EventCounts))
		for k := range fn.EventCounts {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var parts []string
		for _, k := range keys {
			parts = append(parts, fmt.Sprintf("%s=%d", k, fn.EventCounts[k]))
		}
		b.WriteString(strings.Join(parts, ", "))
		b.WriteString("\n")
	}
	if len(fn.RecentEvents) > 0 {
		b.WriteString("    recent_events:\n")
		for _, re := range fn.RecentEvents {
			ts := re.Timestamp
			if ts == "" {
				ts = "-"
			}
			fmt.Fprintf(b, "      - %s %s %s\n", ts, re.Type, formatEventDataInline(re.Data))
		}
	}
}

// formatEnvMap renders a small env map as KEY=val,KEY2=val2
// for inline prompt inclusion. Sorted by key for
// determinism.
func formatEnvMap(env map[string]string) string {
	if len(env) == 0 {
		return ""
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%s", k, env[k]))
	}
	return strings.Join(parts, ",")
}

// formatEventCounts renders a small counts map as
// "type=N,type2=N2" for inline prompt inclusion.
func formatEventCounts(counts map[string]int) string {
	if len(counts) == 0 {
		return ""
	}
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", k, counts[k]))
	}
	return strings.Join(parts, ",")
}

// formatEventDataInline renders a Data map as a short
// one-liner (k=v,k2=v2). Truncated per-value to 64 chars
// so each event line stays compact.
func formatEventDataInline(data map[string]any) string {
	if len(data) == 0 {
		return ""
	}
	keys := make([]string, 0, len(data))
	for k := range data {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		v := data[k]
		var s string
		switch x := v.(type) {
		case string:
			s = x
		case float64:
			s = strconv.FormatFloat(x, 'g', -1, 64)
		case bool:
			s = strconv.FormatBool(x)
		default:
			s = fmt.Sprintf("%v", x)
		}
		parts = append(parts, fmt.Sprintf("%s=%s", k, truncate(s, 64)))
	}
	return "{" + strings.Join(parts, ",") + "}"
}

// truncate clips s to max bytes, appending an ellipsis when
// it had to be cut. Used by the failure-context formatter to
// keep prompts bounded.
func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	if max <= 3 {
		return s[:max]
	}
	return s[:max-3] + "..."
}

// generatorOutputSchema is the JSON schema the generator request
// carries. Constraining the provider to a valid WorkflowSpec shape
// is the single most important reliability measure in the whole
// orchestrator: every provider's RunV2 uses this to (a) instruct
// the model to produce JSON, and (b) parse the result into
// Result.JSON, which we then validate again on the Go side.
//
// The schema is a subset of workflow.WorkflowSpec; fields the
// generator rarely needs (imports, hooks, steps) are intentionally
// omitted so the model is not tempted to invent them.
func generatorOutputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"required": []string{"name", "nodes"},
		"additionalProperties": true,
		"properties": map[string]any{
			"version": map[string]any{
				"type":    "string",
				"enum":    []string{"1", "2"},
				"default": "1",
			},
			"name": map[string]any{
				"type":    "string",
				"pattern": "^[a-z0-9][a-z0-9-]{0,63}$",
			},
			"description": map[string]any{"type": "string"},
			"inputs": map[string]any{
				"type":                 "object",
				"additionalProperties": true,
			},
			"vars": map[string]any{
				"type":                 "object",
				"additionalProperties": true,
			},
			"defaults": map[string]any{"type": "object"},
			"execution": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"max_concurrency":        map[string]any{"type": "integer", "minimum": 1},
					"fail_fast":              map[string]any{"type": "boolean"},
					"pause_when_fail":        map[string]any{"type": "boolean"},
					"output_dir":             map[string]any{"type": "string"},
					"max_node_output_bytes":  map[string]any{"type": "integer", "minimum": 0},
				},
				"additionalProperties": true,
			},
			"nodes": map[string]any{
				"type":     "array",
				"minItems": 1,
				"items": map[string]any{
					"type":                 "object",
					"required":             []string{"id", "kind"},
					"additionalProperties": true,
					"properties": map[string]any{
						"id": map[string]any{
							"type":    "string",
							"pattern": "^[a-z0-9_]{1,64}$",
						},
						"kind": map[string]any{
							"type": "string",
							"enum": []string{"agent", "bash", "transform", "extension", "map", "noop", "approval"},
						},
						"depends_on":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"when":              map[string]any{"type": "string"},
						"provider":          map[string]any{"enum": []string{"codex", "claude", "pi", "opencode"}},
						"model":             map[string]any{"type": "string"},
						"system":            map[string]any{"type": "string"},
						"prompt":            map[string]any{"type": "string"},
						"command":           map[string]any{"type": "string"},
						"shell":             map[string]any{"type": "string"},
						"operation":         map[string]any{"type": "string"},
						"input":             map[string]any{},
						"with":              map[string]any{"type": "object"},
						"concurrency":       map[string]any{"type": "integer", "minimum": 1},
						"max_items":         map[string]any{"type": "integer", "minimum": 1},
						"for_each":          map[string]any{"type": "string"},
						"go_to_if":          map[string]any{"type": "object"},
						"timeout":           map[string]any{"type": "integer", "minimum": 0},
						"retries":           map[string]any{"type": "integer", "minimum": 0},
						"continue_on_error": map[string]any{"type": "boolean"},
						"permission":        map[string]any{"type": "object"},
						"sandbox":           map[string]any{"type": "object"},
						"output_schema":     map[string]any{"type": "object"},
						"resilience":        map[string]any{"type": "object"},
						"artifacts":         map[string]any{"type": "array"},
					},
				},
			},
		},
	}
}

// stringifyForPrompt renders a value for inclusion in a prompt
// without leaking secrets or huge structures. Used for the
// initial-inputs preamble in the resolver's first prompt.
func stringifyForPrompt(v any) string {
	switch v.(type) {
	case string, bool, int, int64, float64:
		return fmt.Sprint(v)
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return "<unprintable>"
		}
		return string(b)
	}
}
