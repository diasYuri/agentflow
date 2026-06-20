package goal

import (
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/lipgloss"
)

// spinnerTickInterval is the frame step for the running-stage
// indicator. 80ms is fast enough to look "alive" without
// burning idle CPU; the orchestrator emits at most a few
// events per second so the spinner is the only thing
// redrawing on tick.
const spinnerTickInterval = 80 * time.Millisecond

// spinnerStyle returns the lipgloss style for the running
// spinner. The accent color from the theme reads as "active"
// in any terminal and matches the running-glyph used in the
// timeline pane.
func spinnerStyle() lipgloss.Style {
	return lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#5B21B6", Dark: "#A78BFA"})
}

// newSpinner constructs the running-stage indicator. The Dot
// style works in any TTY (it is the default across most Charm
// UIs) and renders cleanly inside the timeline pane next to
// the active phase label.
func newSpinner() spinner.Model {
	s := spinner.New()
	s.Spinner = spinner.Dot
	s.Style = spinnerStyle()
	return s
}

// spinnerTick returns a tickMsg timestamped at the current
// moment. The model's Update re-issues this command on every
// tick to keep the spinner animating.
func spinnerTick() tickMsg {
	return tickMsg(time.Now())
}

// tickMsg is an alias for time.Time used as a tea.Msg by
// spinnerTick. Using a named type avoids accidental collision
// with bubbletea's own spinner.TickMsg and keeps the model
// code easy to read.
type tickMsg time.Time

