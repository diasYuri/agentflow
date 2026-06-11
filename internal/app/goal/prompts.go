package goal

import (
	"encoding/json"
	"fmt"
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
//   - Ask AT MOST ONE clarifying question per turn, never a list.
//   - When the goal is clear, output a `<refined>` JSON block.
//   - Never generate a workflow spec in this phase — the
//     generator phase does that.
const resolverSystemPrompt = `You are the goal-refinement stage of the agentflow goal orchestrator.

The user typed a free-form goal. Your job is to UNDERSTAND and REFINE it until it is unambiguous enough to plan a workflow against.

Rules:
- Ask at most ONE clarifying question per turn. Never a list.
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
	prompt += "Ask your first clarifying question, or output the <refined> block if the goal is already clear."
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
