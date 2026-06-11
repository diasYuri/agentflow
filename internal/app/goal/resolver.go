package goal

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/diasYuri/agentflow/internal/agentv2"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
)

// Resolver drives the multi-turn refinement conversation between
// the user (via the CLI's turn callback) and the orchestrator
// provider. It carries the session token across turns so the
// provider sees a single conversation.
//
// Resolver is not safe for concurrent use; the orchestrator
// creates a fresh Resolver per goal.
type Resolver struct {
	Provider agentv2.Provider
	Model    string
	System   string
	// Sink receives streaming events. Nil → NoopSink.
	Sink agentv2.Sink
	// MaxRounds caps the conversation. Zero means default.
	MaxRounds int
}

const defaultMaxRefineRounds = 5

// continueSentinel is sent in place of an empty user message on
// resumed turns so the v2 adapters — which reject requests with
// both Prompt and ContinuePrompt empty — stay happy when the user
// just presses Enter on a non-question response. Matches the
// `continuePrompt` helper in the v2 adapter packages.
const continueSentinel = "continue"

// refinedBlock matches the orchestrator's <refined>{...}</refined>
// block. Non-greedy so multiple blocks in a single response all
// match.
var refinedBlock = regexp.MustCompile(`(?s)<refined>\s*(\{.*?\})\s*</refined>`)

// Refine runs the multi-turn refinement conversation. It blocks
// on the turn callback whenever the orchestrator needs user
// input. On success it returns the refined summary and the
// number of turns used.
//
// Loop structure:
//
//   turn 1:    send Prompt (first user message) on a new session.
//   turn N>1:  send ContinuePrompt (the user's reply) on the
//              resumed session, identified by the previous result's
//              Session token.
//
// On every turn we look for a <refined>{...}</refined> block in
// the response. If present, we parse and return. Otherwise the
// response is presented to the user via the turn callback; if it
// looks like a question, the callback returns the user's reply
// which becomes the next ContinuePrompt.
func (r *Resolver) Refine(
	ctx context.Context,
	goal string,
	inputs map[string]any,
	turn ResolverTurn,
) (*corerun.RefinedSummary, int, error) {
	if r.Provider == nil {
		return nil, 0, fmt.Errorf("resolver: provider is required")
	}
	if strings.TrimSpace(goal) == "" {
		return nil, 0, fmt.Errorf("resolver: goal is required")
	}
	maxRounds := r.MaxRounds
	if maxRounds == 0 {
		maxRounds = defaultMaxRefineRounds
	}
	system := r.System
	if system == "" {
		system = resolverSystemPrompt
	}
	sink := r.Sink
	if sink == nil {
		sink = NoopSink{}
	}

	var session *agentv2.Session
	turns := 0
	var userReply string

	for {
		turns++
		if maxRounds > 0 && turns > maxRounds {
			return nil, turns, fmt.Errorf("resolver: exceeded max rounds (%d) without converging", maxRounds)
		}

		var prompt, continuePrompt string
		if session == nil {
			prompt = resolverFirstPrompt(goal, inputs)
		} else {
			// Some v2 providers (and all v1 providers) only
			// read Prompt; on resumed turns the user message
			// lives in ContinuePrompt. Set both so we work
			// with the strictest validators without
			// duplicating data inside the provider.
			prompt = userReply
			continuePrompt = userReply
		}

		req := agentv2.Request{
			Provider:       r.ProviderName(),
			Model:          r.Model,
			System:         system,
			Prompt:         prompt,
			ContinuePrompt: continuePrompt,
			WorkingDir:     "",
			Session:        session,
			MaxRetries:     1,
		}

		result, err := r.Provider.RunV2(ctx, req, sink)
		if err != nil {
			return nil, turns, fmt.Errorf("resolver: provider call failed on turn %d: %w", turns, err)
		}
		if result.Session != nil {
			session = result.Session
		}

		text := strings.TrimSpace(result.Text)
		if text == "" {
			return nil, turns, fmt.Errorf("resolver: provider returned empty text on turn %d", turns)
		}

		// 1. Look for the <refined> block. If present, parse
		//    and return. This is the "ready to generate"
		//    signal.
		if summary, ok := parseRefinedBlock(text); ok {
			summary.Rounds = turns
			return summary, turns, nil
		}

		// 2. Otherwise, present the response to the user.
		//    The callback decides whether to ask for input.
		out := TurnOutput{
			Text:           text,
			NeedsUserInput: isQuestion(text),
		}
		in, err := turn(out)
		if err != nil {
			return nil, turns, fmt.Errorf("resolver: turn callback failed: %w", err)
		}
		if in.Done {
			return nil, turns, fmt.Errorf("resolver: user cancelled the conversation")
		}
		if !out.NeedsUserInput && in.UserMessage == "" {
			// Non-question response and the callback did not
			// provide a follow-up (the user just pressed
			// Enter). Loop again with a sentinel "continue"
			// message so the v2 adapters accept the next
			// turn. This is how the orchestrator "thinks out
			// loud" between questions.
			userReply = continueSentinel
			continue
		}
		userReply = in.UserMessage
	}
}

// ProviderName returns the provider name used in agentv2.Request.
func (r *Resolver) ProviderName() string { return "goal-resolver" }

// parseRefinedBlock extracts and validates the orchestrator's
// <refined>{...}</refined> JSON block. Returns the parsed
// RefinedSummary and true on success. On a malformed block it
// returns (nil, false) so the caller treats the response as a
// regular turn and continues the conversation.
func parseRefinedBlock(text string) (*corerun.RefinedSummary, bool) {
	m := refinedBlock.FindStringSubmatch(text)
	if len(m) < 2 {
		return nil, false
	}
	var raw struct {
		Title              string   `json:"title"`
		Slug               string   `json:"slug"`
		Scope              string   `json:"scope"`
		Assumptions        []string `json:"assumptions"`
		AcceptanceCriteria []string `json:"acceptance_criteria"`
	}
	if err := json.Unmarshal([]byte(m[1]), &raw); err != nil {
		return nil, false
	}
	title := strings.TrimSpace(raw.Title)
	if title == "" {
		title = "goal-generated"
	}
	slug := strings.TrimSpace(raw.Slug)
	if slug == "" {
		slug = slugify(title)
	}
	return &corerun.RefinedSummary{
		Title:              title,
		Slug:               slug,
		Scope:              strings.TrimSpace(raw.Scope),
		Assumptions:        raw.Assumptions,
		AcceptanceCriteria: raw.AcceptanceCriteria,
	}, true
}

// isQuestion is a lightweight heuristic for "the orchestrator is
// asking the user a question". It is intentionally simple: end
// with a question mark (after trimming) OR contain a "<question>"
// tag. A full NLU pass is out of scope.
func isQuestion(text string) bool {
	trimmed := strings.TrimRight(text, " \t\n\r")
	if strings.HasSuffix(trimmed, "?") {
		return true
	}
	if strings.Contains(trimmed, "<question>") {
		return true
	}
	return false
}

// slugify turns a title into a slug: lowercase, dashes instead of
// spaces, ASCII letters and digits only. Anything else becomes a
// dash. The slug is used as the workflow name and the run tag
// prefix, so it MUST be safe for both filesystem paths and tag
// matching.
func slugify(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			prevDash = false
		default:
			if !prevDash && b.Len() > 0 {
				b.WriteRune('-')
				prevDash = true
			}
		}
	}
	out := strings.TrimRight(b.String(), "-")
	if out == "" {
		return "goal"
	}
	return out
}
