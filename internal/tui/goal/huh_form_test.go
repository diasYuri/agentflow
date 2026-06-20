package goal

import (
	"strings"
	"testing"
)

// TestFormatResultMsgForFormEmpty asserts that the helper
// returns the title alone when the refined summary has no
// scope or criteria.
func TestFormatResultMsgForFormEmpty(t *testing.T) {
	got := formatResultMsgForForm("My Goal", "", nil)
	if got != "My Goal" {
		t.Errorf("got %q, want %q", got, "My Goal")
	}
}

// TestFormatResultMsgForFormWithScope asserts the multi-line
// shape when scope and criteria are set.
func TestFormatResultMsgForFormWithScope(t *testing.T) {
	got := formatResultMsgForForm("My Goal", "do a thing", []string{"runs", "is fast"})
	for _, sub := range []string{"My Goal", "Scope: do a thing", "Acceptance criteria:", "runs", "is fast"} {
		if !strings.Contains(got, sub) {
			t.Errorf("got %q, missing %q", got, sub)
		}
	}
}

// TestConfirmFormBuilds asserts that confirmForm returns a
// non-nil form. We don't run the form here because doing so
// requires a TTY; the runtime path is exercised via the CLI
// integration tests.
func TestConfirmFormBuilds(t *testing.T) {
	form := confirmForm("title", "prompt")
	if form == nil {
		t.Fatal("confirmForm returned nil")
	}
}
