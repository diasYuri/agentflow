package goal

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/diasYuri/agentflow/internal/agentv2"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

// Generator turns a refined goal into a workflow.Spec by asking
// the provider to emit a JSON document constrained by the
// generator output schema. The provider's RunV2 is used directly
// (not the runtime dispatch path) so we can:
//
//   - carry a session token for retry turns
//   - inject the schema as OutputSchema
//   - parse the result into Result.JSON and then into a
//     workflow.Spec on the Go side
//
// When OutputSchema is not honored by the provider (some providers
// only return text), the generator falls back to scanning
// Result.Text for a JSON block and parsing that. The fallback
// always returns a non-nil spec on success.
type Generator struct {
	Provider agentv2.Provider
	// Model is the model name forwarded to the provider. Empty
	// means "provider default".
	Model string
	// System is the system prompt. When empty, generatorSystemPrompt
	// is used.
	System string
	// MaxRetries caps the number of validation retries. Zero means
	// defaultMaxGenerateRetries. Negative disables the cap, so
	// the generator retries until the provider produces a spec
	// the validator accepts.
	MaxRetries int
	// Sink is the agentv2.Sink that receives streaming events. When
	// nil, NoopSink is used.
	Sink agentv2.Sink
	// Validator, when non-nil, is called on every attempt. A
	// non-empty error string from Validator drives a retry.
	Validator *Validator
	// OnAttempt, when non-nil, is invoked at three points per
	// attempt: "running" at the start, "error" when validation
	// fails (errMsg carries the report), "ok" when the attempt
	// succeeds. The orchestrator installs a closure that
	// translates these into observer.Event values. Nil is no-op.
	OnAttempt func(attempt int, status, errMsg string)
}

const defaultMaxGenerateRetries = 3

// Generate calls the provider until it produces a workflow.Spec
// that passes Validator.Validate, or until the retry budget is
// exhausted. The returned spec is always non-nil on a nil error.
//
// The first call sends the first user prompt; subsequent calls
// reuse the same session token and send a retry prompt with the
// validator's feedback. This is the standard "fix the spec"
// loop documented in the plan.
func (g *Generator) Generate(ctx context.Context, refinedJSON string) (*coreworkflow.WorkflowSpec, int, error) {
	if g.Provider == nil {
		return nil, 0, fmt.Errorf("generator: provider is required")
	}
	maxRetries := g.MaxRetries
	if maxRetries == 0 {
		maxRetries = defaultMaxGenerateRetries
	}
	sink := g.Sink
	if sink == nil {
		sink = NoopSink{}
	}
	system := g.System
	if system == "" {
		system = generatorSystemPrompt
	}

	var session *agentv2.Session
	var lastSpec *coreworkflow.WorkflowSpec
	var lastRaw string
	attempts := 0

	// A negative maxRetries means "retry until the validator
	// accepts the spec" — the caller has explicitly opted out of
	// the bounded retry budget. A non-negative cap keeps the
	// original attempt <= maxRetries semantics.
	infinite := maxRetries < 0
	for attempt := 0; infinite || attempt <= maxRetries; attempt++ {
		attempts++
		if g.OnAttempt != nil {
			g.OnAttempt(attempts, "running", "")
		}
		var prompt, continuePrompt string
		if attempt == 0 {
			prompt = generatorFirstPrompt(refinedJSON)
		} else {
			continuePrompt = generatorRetryPrompt(lastRaw, lastValidation)
		}

		req := agentv2.Request{
			Provider:       g.ProviderName(),
			Model:          g.Model,
			System:         system,
			Prompt:         prompt,
			ContinuePrompt: continuePrompt,
			WorkingDir:     "",
			OutputSchema:   generatorOutputSchema(),
			Session:        session,
			MaxRetries:     1,
		}

		result, err := g.Provider.RunV2(ctx, req, sink)
		if err != nil {
			return nil, attempts, fmt.Errorf("generator: provider call failed on attempt %d: %w", attempts, err)
		}
		if result.Session != nil {
			session = result.Session
		}

		rawJSON, err := extractJSON(result)
		if err != nil {
			lastValidation = "could not parse JSON: " + err.Error()
			lastRaw = result.Text
			if g.OnAttempt != nil {
				g.OnAttempt(attempts, "error", lastValidation)
			}
			continue
		}
		lastRaw = rawJSON

		spec, err := parseSpecFromJSON(rawJSON)
		if err != nil {
			lastValidation = "could not decode workflow.Spec: " + err.Error()
			if g.OnAttempt != nil {
				g.OnAttempt(attempts, "error", lastValidation)
			}
			continue
		}
		// Defensive: when the spec is v1, strip any v2-only
		// fields (imports/outputs/hooks/steps) the LLM may
		// have emitted. The v1 validator rejects these
		// fields, and the YAML loader would reject them at
		// launch time even if the in-memory validator passed
		// (the LLM frequently emits `"imports": null`, which
		// round-trips through the YAML marshaller as
		// `imports: []` and trips the loader's check). The
		// spec.go omitempty fix is the primary defense;
		// this is a backstop.
		stripV2FieldsForV1(spec)
		lastSpec = spec

		// Run our validator. The result is empty on success.
		if g.Validator != nil {
			report, vErr := g.Validator.Validate(spec)
			if vErr != nil {
				return spec, attempts, fmt.Errorf("generator: validator internal error: %w", vErr)
			}
			if report != "" {
				lastValidation = report
				if g.OnAttempt != nil {
					g.OnAttempt(attempts, "error", report)
				}
				continue
			}
		}
		if g.OnAttempt != nil {
			g.OnAttempt(attempts, "ok", "")
		}
		return spec, attempts, nil
	}

	// Retries exhausted. If we have a last spec, return it with
	// the last validation report so the caller can show the user
	// what went wrong.
	if lastSpec != nil {
		return lastSpec, attempts, fmt.Errorf("generator: spec failed validation after %d attempts: %s", attempts, lastValidation)
	}
	return nil, attempts, fmt.Errorf("generator: failed after %d attempts: %s", attempts, lastValidation)
}

// ProviderName returns the provider name to use in agentv2.Request.
// Always "unknown" for ad-hoc generators; callers can pre-set
// Provider with a name tag if they need to differentiate.
func (g *Generator) ProviderName() string { return "goal-generator" }

// lastValidation is the report from the most recent failed
// validation; it is consumed by the next retry prompt. Package
// level so we do not have to thread it through every return.
//
// This is a single-goroutine concern — Generator.Generate is not
// safe for concurrent use, which is fine because the orchestrator
// is single-threaded.
var lastValidation string

// extractJSON returns the JSON object the provider produced.
// Order of preference:
//
//  1. Result.JSON, when the provider already parsed the schema.
//  2. Result.Text, scanned for a ```json ... ``` block.
//  3. Result.Text, scanned for a single top-level { ... } object.
//
// Returns the raw JSON bytes (no whitespace normalization).
func extractJSON(result agentv2.Result) (string, error) {
	if result.JSON != nil {
		switch v := result.JSON.(type) {
		case string:
			return v, nil
		case []byte:
			return string(v), nil
		default:
			b, err := json.Marshal(v)
			if err != nil {
				return "", fmt.Errorf("json marshal: %w", err)
			}
			return string(b), nil
		}
	}
	text := strings.TrimSpace(result.Text)
	if text == "" {
		return "", fmt.Errorf("provider returned empty result")
	}
	if blk := fencedJSONBlock(text); blk != "" {
		return blk, nil
	}
	if obj := firstJSONObject(text); obj != "" {
		return obj, nil
	}
	return "", fmt.Errorf("no JSON object found in provider response")
}

var fencedJSON = regexp.MustCompile("(?s)```(?:json)?\\s*(\\{.*?\\})\\s*```")

func fencedJSONBlock(text string) string {
	if m := fencedJSON.FindStringSubmatch(text); len(m) >= 2 {
		return strings.TrimSpace(m[1])
	}
	return ""
}

// firstJSONObject finds the first balanced top-level {...} block
// in text. It is intentionally simple: it scans for the first
// '{' and then walks forward tracking nesting depth, ignoring
// braces that appear inside strings. Good enough for orchestrator
// responses, which are short and rarely contain nested objects
// with stray braces.
func firstJSONObject(text string) string {
	start := strings.IndexByte(text, '{')
	if start < 0 {
		return ""
	}
	depth := 0
	inString := false
	escape := false
	for i := start; i < len(text); i++ {
		c := text[i]
		if inString {
			if escape {
				escape = false
				continue
			}
			switch c {
			case '\\':
				escape = true
			case '"':
				inString = false
			}
			continue
		}
		switch c {
		case '"':
			inString = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return text[start : i+1]
			}
		}
	}
	return ""
}

// parseSpecFromJSON decodes raw JSON into a workflow.WorkflowSpec.
// We accept both the full spec and a bare array of nodes (a
// common orchestrator shortcut); in the latter case we wrap it
// in a minimal WorkflowSpec with the name derived from the
// "name" or "title" field if present.
func parseSpecFromJSON(raw string) (*coreworkflow.WorkflowSpec, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("empty json")
	}

	// Try full spec first.
	var spec coreworkflow.WorkflowSpec
	if err := json.Unmarshal([]byte(trimmed), &spec); err == nil && spec.Name != "" && len(spec.Nodes) > 0 {
		if spec.Version == "" {
			spec.Version = coreworkflow.WorkflowVersion1
		}
		return &spec, nil
	}

	// Try the bare "nodes" wrapper.
	var wrapper struct {
		Name        string                  `json:"name,omitempty"`
		Description string                  `json:"description,omitempty"`
		Nodes       []coreworkflow.NodeSpec `json:"nodes"`
	}
	if err := json.Unmarshal([]byte(trimmed), &wrapper); err == nil && len(wrapper.Nodes) > 0 {
		name := strings.TrimSpace(wrapper.Name)
		if name == "" {
			name = "goal-generated"
		}
		return &coreworkflow.WorkflowSpec{
			Version:     coreworkflow.WorkflowVersion1,
			Name:        name,
			Description: wrapper.Description,
			Nodes:       wrapper.Nodes,
		}, nil
	}

	return nil, fmt.Errorf("response is neither a complete workflow.Spec nor a {nodes:[...]} wrapper")
}

// stripV2FieldsForV1 clears the v2-only fields on spec and on
// every node when its version is v1. The v1 validator rejects:
//
//   - spec-level v2 fields: imports, outputs, hooks, steps
//   - node-level v2 fields: ref, params, outputs
//
// The YAML loader also rejects non-empty imports. Even when
// the LLM emits `"imports": null` (which unmarshals to a nil
// slice and passes the in-memory validator), the YAML
// marshaller without `omitempty` would write `imports: []` and
// the YAML loader would re-introduce a non-nil empty slice —
// tripping the use-case validator at launch time. Same for
// `params: {}` and `outputs: {}` on nodes: the YAML roundtrip
// reinjects them as non-nil empty maps, and the v1 validator's
// `validateV1WorkflowScope` walks every node rejecting
// `node.Params != nil`. The WorkflowSpec and NodeSpec yaml
// tags are now omitempty, but we still strip here as a
// backstop in case a future code path introduces a v2 field
// without updating the strip helper.
func stripV2FieldsForV1(spec *coreworkflow.WorkflowSpec) {
	if spec == nil {
		return
	}
	if spec.Version != coreworkflow.WorkflowVersion1 {
		return
	}
	spec.Imports = nil
	spec.Outputs = nil
	spec.Hooks = nil
	spec.Steps = nil
	stripV2FieldsForV1Nodes(spec.Nodes)
}

// stripV2FieldsForV1Nodes clears the v2-only fields (Ref, Params,
// Outputs) on every node, recursively descending into nested node
// trees so that `for_each` sub-nodes are also stripped. Mirrors
// the per-node check in `validateV1WorkflowScope`.
func stripV2FieldsForV1Nodes(nodes []coreworkflow.NodeSpec) {
	for i := range nodes {
		nodes[i].Ref = ""
		nodes[i].Params = nil
		nodes[i].Outputs = nil
		if len(nodes[i].Nodes) > 0 {
			stripV2FieldsForV1Nodes(nodes[i].Nodes)
		}
	}
}
