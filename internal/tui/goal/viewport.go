package goal

import "github.com/charmbracelet/bubbles/viewport"

// newViewport constructs a viewport with sensible defaults for
// the goal REPL. The viewport renders its content with the
// default style; per-pane lipgloss styles are applied by the
// caller after View() returns.
func newViewport() viewport.Model {
	vp := viewport.New(0, 0)
	vp.MouseWheelEnabled = true
	return vp
}
