package goal

import (
	"context"
	"errors"

	"github.com/diasYuri/agentflow/internal/agentv2"
)

// scriptedProvider drives the resolver/generator with a
// caller-supplied sequence of responses. Each call consumes
// the next entry; when the sequence is exhausted it returns
// the configured exhaustion error (default: "no scripted
// response"). The provider supports both response styles used
// by the orchestrator: the resolver/generator set
// req.Provider to "goal-resolver" / "goal-generator", so
// callers can build a single ordered list of responses and
// each call to RunV2 advances the cursor.
//
// Two construction modes:
//
//   - NewSequencedProvider(responses...) for ordered tests
//     (resolver turn-by-turn).
//   - NewMappedProvider(map[provider]Result) for tests that
//     want a single canned response per logical provider
//     (orchestrator happy path).
type scriptedProvider struct {
	responses   []agentv2.Result
	calls       int
	errOnExhaust error
}

// NewSequencedProvider returns a provider that returns
// responses[0] on the first call, responses[1] on the second,
// and so on. The errOnExhaust error is returned when the
// sequence is exhausted.
func newSequencedProvider(errOnExhaust error, responses ...agentv2.Result) *scriptedProvider {
	return &scriptedProvider{
		responses:    responses,
		errOnExhaust: errOnExhaust,
	}
}

// NewMappedProvider returns a provider that returns the same
// scripted result on every call. Convenience for tests that
// only need one canned response.
func newMappedProvider(result agentv2.Result) *scriptedProvider {
	return &scriptedProvider{
		responses:    []agentv2.Result{result},
		errOnExhaust: errors.New("scripted provider: unexpected call"),
	}
}

func (p *scriptedProvider) RunV2(ctx context.Context, req agentv2.Request, sink agentv2.Sink) (agentv2.Result, error) {
	p.calls++
	if p.calls > len(p.responses) {
		if p.errOnExhaust != nil {
			return agentv2.Result{}, p.errOnExhaust
		}
		return agentv2.Result{}, errors.New("no scripted response")
	}
	r := p.responses[p.calls-1]
	if r.Session == nil {
		session := agentv2.NewSession("scripted")
		r.Session = &session
	}
	return r, nil
}

var _ agentv2.Provider = (*scriptedProvider)(nil)
