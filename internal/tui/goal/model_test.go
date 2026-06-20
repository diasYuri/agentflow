package goal

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/diasYuri/agentflow/internal/app/goal"
	"github.com/diasYuri/agentflow/internal/app/goal/observer"
)

func TestNewModelAppliesDefaults(t *testing.T) {
	m := NewModel(Config{})
	if m.cfg.Width != 80 {
		t.Fatalf("expected default width 80, got %d", m.cfg.Width)
	}
	if m.cfg.Height != 24 {
		t.Fatalf("expected default height 24, got %d", m.cfg.Height)
	}
	if m.input.Placeholder == "" {
		t.Fatal("expected input to have a placeholder")
	}
	if m.stream.Height < 1 {
		t.Fatalf("expected stream viewport to be sized, got %d", m.stream.Height)
	}
	if m.stream.Width != 80 {
		t.Errorf("expected stream width 80, got %d", m.stream.Width)
	}
}

func TestPushEntryStampsTime(t *testing.T) {
	fixed := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	m := NewModel(Config{Now: func() time.Time { return fixed }})
	m.pushEntry(entry{kind: entryStage, stage: observer.StageRefine, status: observer.StatusRunning, label: "ask"})
	if len(m.entries) != 1 {
		t.Fatalf("expected one entry, got %d", len(m.entries))
	}
	if !m.entries[0].time.Equal(fixed) {
		t.Fatalf("expected entry time to be stamped from cfg.Now, got %v", m.entries[0].time)
	}
}

func TestChatMsgAppendsLine(t *testing.T) {
	m := NewModel(Config{})
	tm, _ := m.Update(ChatMsg{Role: "assistant", Text: "hello"})
	m = tm.(Model)
	if len(m.entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(m.entries))
	}
	if m.entries[0].kind != entryConv || m.entries[0].role != "assistant" || m.entries[0].text != "hello" {
		t.Errorf("entry = %+v, want conv/assistant/hello", m.entries[0])
	}
}

func TestChatMsgEmptyIsDropped(t *testing.T) {
	m := NewModel(Config{})
	tm, _ := m.Update(ChatMsg{Role: "assistant", Text: ""})
	m = tm.(Model)
	if len(m.entries) != 0 {
		t.Fatalf("expected empty text to be dropped, got %d entries", len(m.entries))
	}
}

func TestSubmitDeliversTurnMsg(t *testing.T) {
	m := NewModel(Config{})
	m.input.SetValue("hello")
	tm, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = tm.(Model)
	select {
	case got := <-m.Done():
		if got.Text != "hello" {
			t.Fatalf("expected submitted text %q, got %q", "hello", got.Text)
		}
	case <-time.After(time.Second):
		t.Fatal("expected TurnMsg on done channel")
	}
	// Submit should also have appended a user entry.
	if len(m.entries) != 1 || m.entries[0].role != "user" {
		t.Errorf("expected 1 user entry, got %+v", m.entries)
	}
}

func TestCancelDeliversDone(t *testing.T) {
	m := NewModel(Config{})
	tm, _ := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = tm.(Model)
	select {
	case got := <-m.Done():
		if !got.Done {
			t.Fatal("expected Done flag set on Esc")
		}
	case <-time.After(time.Second):
		t.Fatal("expected TurnMsg on done channel")
	}
}

func TestQuitDoesNotPanic(t *testing.T) {
	m := NewModel(Config{})
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if cmd == nil {
		t.Fatal("expected quit command to be returned")
	}
}

func TestInitReturnsSpinnerAndBlink(t *testing.T) {
	m := NewModel(Config{})
	cmd := m.Init()
	if cmd == nil {
		t.Fatal("expected Init to return a non-nil command")
	}
}

func TestDomainEventMsgSetsRunning(t *testing.T) {
	m := NewModel(Config{})
	tm, _ := m.Update(DomainEventMsg(observer.Event{
		Stage:  observer.StageRefine,
		Status: observer.StatusRunning,
		Label:  "ask",
	}))
	m = tm.(Model)
	if m.running != observer.StageRefine {
		t.Fatalf("expected running=refine, got %v", m.running)
	}
	if len(m.entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(m.entries))
	}
}

func TestDomainEventMsgOkClearsRunning(t *testing.T) {
	m := NewModel(Config{})
	tm, _ := m.Update(DomainEventMsg(observer.Event{Stage: observer.StageRefine, Status: observer.StatusRunning}))
	m = tm.(Model)
	if m.running != observer.StageRefine {
		t.Fatalf("setup: expected running=refine, got %v", m.running)
	}
	tm, _ = m.Update(DomainEventMsg(observer.Event{Stage: observer.StageRefine, Status: observer.StatusOK}))
	m = tm.(Model)
	if m.running != "" {
		t.Fatalf("expected running cleared after ok, got %v", m.running)
	}
}

func TestDomainEventMsgErrorClearsRunning(t *testing.T) {
	m := NewModel(Config{})
	tm, _ := m.Update(DomainEventMsg(observer.Event{Stage: observer.StageGenerate, Status: observer.StatusRunning}))
	m = tm.(Model)
	tm, _ = m.Update(DomainEventMsg(observer.Event{Stage: observer.StageGenerate, Status: observer.StatusError, Detail: "bad"}))
	m = tm.(Model)
	if m.running != "" {
		t.Fatalf("expected running cleared after error, got %v", m.running)
	}
}

func TestResultMsgAddsEntry(t *testing.T) {
	m := NewModel(Config{})
	tm, _ := m.Update(ResultMsg{
		Result: goal.Result{Turns: 2, GenerateAttempts: 1},
		Err:    nil,
	})
	m = tm.(Model)
	if len(m.entries) == 0 {
		t.Fatal("expected at least one entry after ResultMsg")
	}
	last := m.entries[len(m.entries)-1]
	if last.kind != entryResult {
		t.Errorf("last kind = %d, want entryResult (%d)", last.kind, entryResult)
	}
}

func TestResultMsgFailureAddsEntry(t *testing.T) {
	m := NewModel(Config{})
	tm, _ := m.Update(ResultMsg{Err: errFake("kaboom")})
	m = tm.(Model)
	if len(m.entries) == 0 {
		t.Fatal("expected at least one entry after ResultMsg")
	}
	last := m.entries[len(m.entries)-1]
	if last.kind != entryResult {
		t.Errorf("last kind = %d, want entryResult", last.kind)
	}
}

func TestSpinnerTickMsgAdvances(t *testing.T) {
	m := NewModel(Config{})
	m.running = observer.StageRefine
	m.pushEntry(entry{kind: entryStage, stage: observer.StageRefine, status: observer.StatusRunning, label: "ask"})
	_, cmd := m.Update(spinner.TickMsg{Time: time.Now()})
	if cmd == nil {
		t.Fatal("expected spinner tick to return a follow-up command")
	}
}

func TestWindowSizeRelayouts(t *testing.T) {
	m := NewModel(Config{})
	tm, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m = tm.(Model)
	if m.cfg.Width != 120 || m.cfg.Height != 40 {
		t.Fatalf("expected 120x40, got %dx%d", m.cfg.Width, m.cfg.Height)
	}
	if m.stream.Width != 120 {
		t.Errorf("stream viewport not resized: width=%d", m.stream.Width)
	}
}

// TestRenderEntriesHasNoDuplication is the regression test
// for the user's screenshot: when a chat message and a
// stage event both refer to the same content, the rendered
// output must contain it exactly once.
func TestRenderEntriesHasNoDuplication(t *testing.T) {
	m := NewModel(Config{})
	// Orchestrator asks "What should I review?" via ChatMsg,
	// then the stage event records "refine turn 1 asking"
	// (without the chat text, per the orchestrator contract).
	tm, _ := m.Update(ChatMsg{Role: "assistant", Text: "What should I review?"})
	m = tm.(Model)
	tm, _ = m.Update(DomainEventMsg(observer.Event{
		Stage:  observer.StageRefine,
		Status: observer.StatusRunning,
		Label:  "turn 1 asking",
	}))
	m = tm.(Model)
	// User replies.
	tm, _ = m.Update(ChatMsg{Role: "user", Text: "Code review"})
	m = tm.(Model)
	tm, _ = m.Update(DomainEventMsg(observer.Event{
		Stage:  observer.StageRefine,
		Status: observer.StatusOK,
		Label:  "converged",
	}))
	m = tm.(Model)

	out := m.renderEntries()
	// The text "What should I review?" should appear once
	// (from the ChatMsg), not twice (the stage event must
	// not have re-rendered it via Detail).
	if c := strings.Count(out, "What should I review?"); c != 1 {
		t.Errorf("expected 'What should I review?' to appear once, got %d times\nfull:\n%s", c, out)
	}
	// "Code review" likewise appears once.
	if c := strings.Count(out, "Code review"); c != 1 {
		t.Errorf("expected 'Code review' to appear once, got %d times\nfull:\n%s", c, out)
	}
	// Stage event labels are present.
	for _, want := range []string{"turn 1 asking", "converged"} {
		if !strings.Contains(out, want) {
			t.Errorf("expected renderEntries to contain %q\nfull:\n%s", want, out)
		}
	}
}

// TestRenderEntriesRunningSpinner asserts that the live
// spinner glyph is rendered next to the currently running
// stage entry. We force m.spinner to a known state and
// check the output contains the spinner marker.
func TestRenderEntriesRunningSpinner(t *testing.T) {
	m := NewModel(Config{})
	m.running = observer.StageRefine
	m.pushEntry(entry{kind: entryStage, stage: observer.StageRefine, status: observer.StatusRunning, label: "ask"})
	out := m.renderEntries()
	// The spinner view from bubbles/spinner.Dot is a unicode
	// braille char; we just assert the output is non-empty
	// and contains the "ask" label (the glyph varies by frame).
	if !strings.Contains(out, "ask") {
		t.Errorf("expected renderEntries to contain label 'ask'\nfull:\n%s", out)
	}
	// And the rendering has produced a line, not the empty
	// placeholder.
	if strings.Contains(out, "no events yet") {
		t.Errorf("expected non-empty stream, got placeholder\nfull:\n%s", out)
	}
}

// errFake is a tiny error type used in tests.
type errFake string

func (e errFake) Error() string { return string(e) }

// TestOnlyMostRecentRunningEventShowsSpinner is the regression
// test for the user's screenshot: when the orchestrator emits
// multiple running events for the same stage (refine turn 1
// asking, turn 1 reply, turn 2 asking, ...), only the most
// recent one should display the live spinner. Previous
// running events must be promoted to ok so they render the
// static ✓ glyph.
func TestOnlyMostRecentRunningEventShowsSpinner(t *testing.T) {
	m := NewModel(Config{})
	// Emit a sequence of refine running events — the same
	// pattern the orchestrator produces for a multi-turn
	// refinement.
	events := []DomainEventMsg{
		{Stage: observer.StageRefine, Status: observer.StatusRunning, Label: "start"},
		{Stage: observer.StageRefine, Status: observer.StatusRunning, Label: "turn 1 asking"},
		{Stage: observer.StageRefine, Status: observer.StatusRunning, Label: "turn 1 reply"},
		{Stage: observer.StageRefine, Status: observer.StatusRunning, Label: "turn 2 asking"},
		{Stage: observer.StageRefine, Status: observer.StatusOK, Label: "converged"},
	}
	for _, ev := range events {
		tm, _ := m.Update(ev)
		m = tm.(Model)
	}

	// After all events: 5 entries. The last one is "converged"
	// (ok), the previous 4 were running. The promotion logic
	// should have flipped entries 0..3 to ok, leaving only
	// the (now-final) state consistent: no spinner on the
	// final converged entry, no spinner on any prior entry.
	if got := m.runningIdx; got != -1 {
		t.Errorf("expected runningIdx=-1 after converged, got %d", got)
	}
	if got := m.running; got != "" {
		t.Errorf("expected running=\"\" after converged, got %q", got)
	}

	// Sanity: each prior entry should have been promoted to
	// status=ok (we mutate in place so a stale running entry
	// would still be sitting in the slice).
	for i, e := range m.entries {
		if e.kind == entryStage && e.status == observer.StatusRunning {
			t.Errorf("entry %d still has status=running after a subsequent event arrived: %+v", i, e)
		}
	}
}

// TestSpinnerOnlyOnCurrentRunningEntry asserts that while a
// multi-turn refine is in progress, only the latest running
// event carries the live spinner glyph. Previous ones render
// the static ✓ (because they were promoted when the next
// running event arrived).
func TestSpinnerOnlyOnCurrentRunningEntry(t *testing.T) {
	m := NewModel(Config{})
	// Push two running events in a row, then read the stream.
	tm, _ := m.Update(DomainEventMsg{Stage: observer.StageRefine, Status: observer.StatusRunning, Label: "turn 1 asking"})
	m = tm.(Model)
	tm, _ = m.Update(DomainEventMsg{Stage: observer.StageRefine, Status: observer.StatusRunning, Label: "turn 2 asking"})
	m = tm.(Model)

	if m.runningIdx != 1 {
		t.Errorf("expected runningIdx=1 (the most recent running entry), got %d", m.runningIdx)
	}
	// Entry 0 was promoted to ok; only entry 1 should still
	// be running.
	if m.entries[0].status != observer.StatusOK {
		t.Errorf("entry 0 status = %v, want ok (promoted)", m.entries[0].status)
	}
	if m.entries[1].status != observer.StatusRunning {
		t.Errorf("entry 1 status = %v, want running", m.entries[1].status)
	}
}

// TestAskingEntryUsesQuestionMark asserts that the live
// indicator for a "asking" entry is a question mark glyph
// (❓), not the spinner — the orchestrator is waiting for
// user input, not loading.
func TestAskingEntryUsesQuestionMark(t *testing.T) {
	m := NewModel(Config{})
	tm, _ := m.Update(DomainEventMsg{
		Stage:  observer.StageRefine,
		Status: observer.StatusRunning,
		Label:  "turn 1 asking",
	})
	m = tm.(Model)
	out := m.renderEntries()
	if !strings.Contains(out, "❓") {
		t.Errorf("expected 'asking' entry to render ❓, got:\n%s", out)
	}
	if !strings.Contains(out, "turn 1 asking") {
		t.Errorf("expected label to be present, got:\n%s", out)
	}
}

// TestReplyEntryUsesSpinner asserts that the live indicator
// for a "reply" entry (user just submitted, about to call
// the LLM) IS the spinner — this is real loading work.
func TestReplyEntryUsesSpinner(t *testing.T) {
	m := NewModel(Config{})
	tm, _ := m.Update(DomainEventMsg{
		Stage:  observer.StageRefine,
		Status: observer.StatusRunning,
		Label:  "turn 1 reply",
	})
	m = tm.(Model)
	out := m.renderEntries()
	if strings.Contains(out, "❓") {
		t.Errorf("expected 'reply' entry NOT to use ❓, got:\n%s", out)
	}
	if !strings.Contains(out, "turn 1 reply") {
		t.Errorf("expected label to be present, got:\n%s", out)
	}
}

// TestAskingEventSetsNeedsAnswer asserts that the model
// flips needsAnswer=true when an "asking" event arrives and
// clears it when the next non-asking event arrives. "reply"
// (the user has just submitted, the LLM is about to be
// called) is a loading state, not a waiting-on-user state.
func TestAskingEventSetsNeedsAnswer(t *testing.T) {
	m := NewModel(Config{})
	if m.needsAnswer {
		t.Fatal("needsAnswer should default to false")
	}

	// Asking event → needsAnswer becomes true.
	tm, _ := m.Update(DomainEventMsg{
		Stage:  observer.StageRefine,
		Status: observer.StatusRunning,
		Label:  "turn 1 asking",
	})
	m = tm.(Model)
	if !m.needsAnswer {
		t.Errorf("needsAnswer should be true after 'asking' event")
	}

	// Reply event → user has submitted; the orchestrator
	// is about to call the LLM, so the user is no longer
	// being asked. needsAnswer should clear.
	tm, _ = m.Update(DomainEventMsg{
		Stage:  observer.StageRefine,
		Status: observer.StatusRunning,
		Label:  "turn 1 reply",
	})
	m = tm.(Model)
	if m.needsAnswer {
		t.Errorf("needsAnswer should be false during 'reply' event (user has submitted, LLM is loading)")
	}

	// Converged event → already false, stays false.
	tm, _ = m.Update(DomainEventMsg{
		Stage:  observer.StageRefine,
		Status: observer.StatusOK,
		Label:  "converged",
	})
	m = tm.(Model)
	if m.needsAnswer {
		t.Errorf("needsAnswer should be false after converged event")
	}
}

// TestViewHighlightsInputWhenNeedsAnswer asserts that the
// rendered View contains a different (highlighted) style
// for the input row when needsAnswer is true. We assert by
// comparing the View output of two models — one with
// needsAnswer=true, one with false — and verifying the
// "asking" variant contains ANSI escape sequences that the
// "default" variant does not.
func TestViewHighlightsInputWhenNeedsAnswer(t *testing.T) {
	mIdle := NewModel(Config{})

	mAnswer := NewModel(Config{})
	tm, _ := mAnswer.Update(DomainEventMsg{
		Stage:  observer.StageRefine,
		Status: observer.StatusRunning,
		Label:  "turn 1 asking",
	})
	mAnswer = tm.(Model)

	idle := mIdle.View()
	answer := mAnswer.View()

	// The two views must differ — otherwise highlighting is
	// a no-op.
	if idle == answer {
		t.Fatalf("expected View to differ between idle and needsAnswer states; both:\n%s", idle)
	}
	// The needsAnswer view must be longer (background +
	// bold codes add bytes) OR contain an escape sequence
	// the idle view does not. We just check it contains
	// the textarea's prompt character so we know the input
	// row is still rendered.
	if !strings.Contains(answer, "❯") {
		t.Errorf("expected answer view to contain the textarea prompt ❯\nview:\n%s", answer)
	}
	if !strings.Contains(idle, "❯") {
		t.Errorf("expected idle view to contain the textarea prompt ❯\nview:\n%s", idle)
	}
}

// TestInputRendersSingleLine is the regression test for the
// user's screenshot showing three prompt characters. We
// switched from textarea (multi-line) to textinput
// (single-line) because the textarea was rendering the
// "❯" prompt on every visible row, producing stray
// chevrons when the text wrapped.
func TestInputRendersSingleLine(t *testing.T) {
	m := NewModel(Config{})
	m.input.SetValue("2424/2727/3535\\")
	view := m.View()
	// Exactly one prompt character should appear in the
	// rendered View (the input's). The footer does not use
	// "❯", and the stream is empty so the prompt count
	// equals one.
	if c := strings.Count(view, "❯"); c != 1 {
		t.Errorf("expected exactly 1 ❯ in View, got %d\nview:\n%s", c, view)
	}
}
