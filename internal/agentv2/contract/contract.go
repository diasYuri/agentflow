package contract

import "github.com/diasYuri/agentflow/internal/agentv2"

type TestingT interface {
	Helper()
	Fatalf(string, ...any)
}

func AssertStreamingSuccess(t TestingT, result agentv2.Result, events []agentv2.Event) {
	t.Helper()
	if result.Session == nil || result.Session.Token == "" {
		t.Fatalf("result session = %#v", result.Session)
	}
	for _, kind := range []agentv2.Kind{agentv2.KindTurnStarted, agentv2.KindSessionStarted, agentv2.KindTurnDelta, agentv2.KindTurnCompleted} {
		if !hasKind(events, kind) {
			t.Fatalf("missing %s in %#v", kind, events)
		}
	}
}

func hasKind(events []agentv2.Event, want agentv2.Kind) bool {
	for _, event := range events {
		if event.Kind == want {
			return true
		}
	}
	return false
}
