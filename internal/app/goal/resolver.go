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
	// MaxQuestions caps how many turns the LLM is allowed to
	// pose a real question to the user. Zero means default (1).
	// Once the cap is reached, isQuestion's verdict is
	// overridden to false and the next turn is driven by a
	// "continue" sentinel — the LLM is forced to converge (or
	// to ask again, in which case it is silenced again until
	// MaxRounds is reached). This is the over-asking guard:
	// without it, a chatty orchestrator can ask 3-4 questions
	// in a row for a goal that was clear on turn 1.
	MaxQuestions int
	// OnTurn, when non-nil, is invoked at three points per turn
	// (kind is "ask" before turn(), "reply" after turn() returns,
	// "converged" once parseRefinedBlock matches). The orchestrator
	// installs a closure that translates these into observer.Event
	// values. Nil is a no-op.
	OnTurn func(turn int, kind, text string)
}

const defaultMaxRefineRounds = 5
const defaultMaxRefineQuestions = 1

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
	questionsAsked := 0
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
		//    signal. If the regex matched but the JSON
		//    failed, push a corrective ContinuePrompt back
		//    to the LLM instead of treating the response as
		//    a regular turn — the LLM signalled convergence,
		//    we should help it converge.
		if summary, err := parseRefinedBlockValue(text); err != nil {
			userReply = "your previous <refined> block had invalid JSON: " + err.Error() +
				". Fix the JSON and re-emit the <refined> block."
			continue
		} else if summary != nil {
			if r.OnTurn != nil {
				r.OnTurn(turns, "converged", "")
			}
			summary.Rounds = turns
			return summary, turns, nil
		}

		// 2. Otherwise, present the response to the user.
		//    The callback decides whether to ask for input.
		//    If the LLM is asking a question but we have
		//    already burned the question budget, downgrade
		//    to a non-question and let the LLM think again.
		needs := isQuestion(text)
		silenced := false
		if needs && r.maxQuestions() > 0 && questionsAsked >= r.maxQuestions() {
			needs = false
			silenced = true
		}
		out := TurnOutput{
			Text:           text,
			NeedsUserInput: needs,
		}
		if r.OnTurn != nil {
			r.OnTurn(turns, "ask", text)
		}
		in, err := turn(out)
		if err != nil {
			return nil, turns, fmt.Errorf("resolver: turn callback failed: %w", err)
		}
		if in.Done {
			return nil, turns, fmt.Errorf("resolver: user cancelled the conversation")
		}
		if r.OnTurn != nil {
			r.OnTurn(turns, "reply", in.UserMessage)
		}
		if out.NeedsUserInput {
			// We actually presented the question to the
			// user (silenced=false) and got a reply. Count
			// it. If the callback did not provide a reply
			// (e.g. --yes auto-accept, or a buggy stub) we
			// still count the question — the budget only
			// governs "user-visible questions asked".
			questionsAsked++
		}
		if silenced {
			// The LLM wanted to ask but we already burned
			// the question budget. Loop with a sentinel so
			// the LLM is forced to either converge or ask
			// again (in which case it will be silenced
			// again until MaxRounds).
			userReply = continueSentinel
			continue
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

// maxQuestions returns the effective question cap. Zero (the
// zero value of a fresh Resolver) means default; negative means
// "no cap at all" (escape hatch for tests that need to drive a
// long conversation).
func (r *Resolver) maxQuestions() int {
	if r.MaxQuestions == 0 {
		return defaultMaxRefineQuestions
	}
	if r.MaxQuestions < 0 {
		return 0
	}
	return r.MaxQuestions
}

// parseRefinedBlock extracts and validates the orchestrator's
// <refined>{...}</refined> JSON block. Returns the parsed
// RefinedSummary and true on success. On a malformed block it
// returns (nil, false) so the caller treats the response as a
// regular turn and continues the conversation.
//
// Prefer parseRefinedBlockValue when you also need the JSON error —
// this wrapper discards it.
func parseRefinedBlock(text string) (*corerun.RefinedSummary, bool) {
	s, err := parseRefinedBlockValue(text)
	if err != nil || s == nil {
		return nil, false
	}
	return s, true
}

// parseRefinedBlockValue returns the parsed RefinedSummary, nil
// if the regex did not match, or an error if the matched block's
// JSON failed to unmarshal. The Resolver uses the error to push
// a corrective ContinuePrompt back to the LLM instead of
// silently treating a malformed <refined> tag as "no block" —
// which was the source of the over-asking bug.
func parseRefinedBlockValue(text string) (*corerun.RefinedSummary, error) {
	m := refinedBlock.FindStringSubmatch(text)
	if len(m) < 2 {
		return nil, nil
	}
	var raw struct {
		Title              string   `json:"title"`
		Slug               string   `json:"slug"`
		Scope              string   `json:"scope"`
		Assumptions        []string `json:"assumptions"`
		AcceptanceCriteria []string `json:"acceptance_criteria"`
	}
	if err := json.Unmarshal([]byte(m[1]), &raw); err != nil {
		return nil, fmt.Errorf("refined block JSON: %w", err)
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
	}, nil
}

// isQuestion is a lightweight heuristic for "the orchestrator is
// asking the user a question". It is intentionally conservative —
// over-asking the user is worse than a missed clarification, and
// most LLM responses are explanations with a rhetorical "?" at the
// end. The criteria, in order:
//
//  1. The text contains a <refined>...</refined> tag (even
//     malformed). The LLM is signalling convergence; we treat
//     that as a non-question and let parseRefinedBlockValue
//     figure out the JSON.
//  2. The text contains an explicit <question>...</question> tag
//     — unambiguous marker.
//  3. The text ends with "?" AND the trimmed response is short
//     (< 280 chars) AND has at most 2 sentences. Long
//     explanations with a rhetorical "Ready to proceed?" at the
//     end are not questions.
//
// A full NLU pass is out of scope.
func isQuestion(text string) bool {
	if refinedBlock.MatchString(text) {
		// LLM tried to converge. parseRefinedBlockValue in
		// the caller will produce a corrective prompt on
		// parse failure. We do not want to also flag this
		// as a user question — that would be over-asking.
		return false
	}
	trimmed := strings.TrimRight(text, " \t\n\r")
	if strings.Contains(trimmed, "<question>") {
		return true
	}
	if !strings.HasSuffix(trimmed, "?") {
		return false
	}
	if len(trimmed) > 280 {
		return false
	}
	// Two-sentence cap: a short "Which file?" is one sentence.
	// A "Here's the plan. Want to proceed?" is two sentences
	// and we still treat it as a question. Three or more is
	// a paragraph and almost always a status update.
	if strings.Count(trimmed, ".")+strings.Count(trimmed, "!") > 1 {
		return false
	}
	return true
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
