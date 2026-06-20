package goal

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/diasYuri/agentflow/internal/app/goal/observer"
	"github.com/diasYuri/agentflow/internal/tui/theme"
)

// renderEntries produces a single stream of timeline lines:
// stage events, chat lines, and the final result card — all
// interleaved in append order. The most recent stage event
// with StatusRunning is rendered with the live spinner glyph
// instead of the static marker.
func (m *Model) renderEntries() string {
	if len(m.entries) == 0 {
		return m.theme.Muted.Render("(no events yet — type your goal below and press enter)")
	}
	var b strings.Builder
	for i, e := range m.entries {
		switch e.kind {
		case entryStage:
			b.WriteString(m.renderStageEntry(i, e))
		case entryConv:
			b.WriteString(m.renderConvEntry(e))
		case entryResult:
			b.WriteString(m.renderResultEntry(e))
		}
		if i < len(m.entries)-1 {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// renderStageEntry formats a single stage event as a single
// line: a glyph (or live indicator for the running entry) plus
// "HH:MM:SS stage status label  detail". The index is the
// entry's position in m.entries; it identifies the single
// live entry that should display the live indicator.
func (m *Model) renderStageEntry(i int, e entry) string {
	ts := m.theme.Muted.Render(e.time.Format("15:04:05"))
	var marker string
	if i == m.runningIdx && e.status == observer.StatusRunning {
		glyph, style := liveGlyphFor(e.label, m.spinner.View(), m.theme)
		marker = style.Render(glyph)
	} else {
		glyph, style := glyphFor(e.status, m.theme)
		marker = style.Render(glyph)
	}
	label := m.theme.Muted.Render(fmt.Sprintf("%s %s %s", e.stage, e.status, e.label))
	line := marker + " " + ts + " " + label
	if e.detail != "" {
		line += "  " + m.theme.Muted.Render(e.detail)
	}
	return line
}

// liveGlyphFor returns the live indicator for a running
// stage entry. "asking" gets a question mark because the
// orchestrator is waiting on the user (not loading). Other
// running states (start, reply, attempt N) get the spinner
// because they represent active LLM work.
func liveGlyphFor(label, spinnerFrame string, th theme.Adaptive) (string, lipgloss.Style) {
	if needsAnswerFromLabel(label) {
		return "❓ ", th.Accent
	}
	return spinnerFrame, th.Spinner
}

// needsAnswerFromLabel reports whether the given stage label
// represents a "waiting on the user" state. Today the only
// such state is "asking" (the orchestrator has produced a
// question and is blocked on the textarea); if the
// orchestrator grows more waiting states, add them here.
func needsAnswerFromLabel(label string) bool {
	return strings.Contains(label, "asking")
}

// renderConvEntry formats a chat line. The user's input is
// prefixed with a chevron and rendered in the User style;
// the assistant's response is run through the cached glamour
// renderer; anything else (system info) renders muted.
func (m *Model) renderConvEntry(e entry) string {
	switch e.role {
	case "user":
		ts := m.theme.Muted.Render(e.time.Format("15:04:05"))
		body := m.theme.User.Render("❯ " + e.text)
		return ts + " " + body
	case "assistant":
		if md, err := m.md.Render(e.text); err == nil && md != "" {
			return md
		}
		return m.theme.Assistant.Render(e.text)
	default:
		return m.theme.Muted.Render(e.text)
	}
}

// renderResultEntry formats the terminal card. Failures use
// the Danger style; success uses Success.
func (m *Model) renderResultEntry(e entry) string {
	if e.err != nil {
		return m.theme.Danger.Render("✗ " + e.text)
	}
	return m.theme.Success.Render("✓ " + e.text)
}

// glyphFor returns the visual marker + a lipgloss style for
// a status. The running marker is empty because the live
// spinner replaces it on the active row (renderStageEntry
// swaps the glyph for spinner.View() when the row is the
// currently running entry).
func glyphFor(s observer.Status, th theme.Adaptive) (string, lipgloss.Style) {
	switch s {
	case observer.StatusOK:
		return "✓ ", th.Success
	case observer.StatusError:
		return "✗ ", th.Danger
	case observer.StatusSkipped:
		return "· ", th.Muted
	case observer.StatusRunning:
		return "  ", th.Spinner
	default:
		return "• ", th.Muted
	}
}

// formatResultMsg formats the final ResultMsg into a single
// human-readable line. The success card uses theme.Success,
// the failure card theme.Danger. The renderer applies the
// style; this function only builds the text.
//
// When the healer ran at least one round (Result.HealAttempts
// > 0) the success line surfaces the heal count so the user
// knows the orchestrator repaired the spec before declaring
// victory. On failure, the underlying RunResult.FailureReason
// (if set) is preferred over the bare error string because
// it carries the most-actionable description of WHY the run
// failed.
func formatResultMsg(r ResultMsg) string {
	if r.Err != nil {
		if r.Result.RunResult != nil && r.Result.RunResult.FailureReason != "" {
			return fmt.Sprintf("goal orchestration failed: %s (last: %v)", r.Result.RunResult.FailureReason, r.Err)
		}
		return fmt.Sprintf("goal orchestration failed: %v", r.Err)
	}
	if r.Result.Refined == nil {
		if r.Result.HealAttempts > 0 {
			return fmt.Sprintf("orchestration completed after %d heal round(s) (no refined summary)", r.Result.HealAttempts)
		}
		return "orchestration completed (no refined summary)"
	}
	title := r.Result.Refined.Title
	healSuffix := ""
	if r.Result.HealAttempts > 0 {
		healSuffix = fmt.Sprintf(" after %d heal round(s)", r.Result.HealAttempts)
	}
	if r.Result.Spec != nil {
		return fmt.Sprintf("orchestration completed%s: %q — %d nodes, %d refine turns, %d generate attempts",
			healSuffix, title, len(r.Result.Spec.Nodes), r.Result.Turns, r.Result.GenerateAttempts)
	}
	return fmt.Sprintf("orchestration completed%s: %q — %d refine turns, %d generate attempts",
		healSuffix, title, r.Result.Turns, r.Result.GenerateAttempts)
}

// subtitle is the muted text next to the header. It adapts
// to terminal width so the header never wraps.
func subtitle(width int) string {
	if width < 60 {
		return ""
	}
	return "charm-powered live REPL"
}
