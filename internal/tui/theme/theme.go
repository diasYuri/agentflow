// Package theme holds the lipgloss styles used by the goal REPL TUI.
//
// The palette is intentionally small and minimalist, similar in spirit
// to the pi agent CLI: no sidebar/header/footer backgrounds, no
// rounded borders, just a handful of semantic colors that adapt to the
// terminal background. Goal-only styles belong to the goal package.
package theme

import (
	"github.com/charmbracelet/lipgloss"
)

// Adaptive is the default style set. All foreground colors use
// lipgloss.AdaptiveColor so the same styles render sensibly on both
// light and dark terminals without an explicit theme switch.
type Adaptive struct {
	User      lipgloss.Style
	Assistant lipgloss.Style
	Muted     lipgloss.Style
	Accent    lipgloss.Style
	Success   lipgloss.Style
	Warning   lipgloss.Style
	Danger    lipgloss.Style
	Code      lipgloss.Style
	// Spinner styles the running-stage indicator. Alias of
	// Accent so the running row in the timeline reads as
	// "active" without adding a new color slot.
	Spinner lipgloss.Style
}

// Default returns the canonical adaptive style set.
func Default() Adaptive {
	accent := lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#5B21B6", Dark: "#A78BFA"})
	return Adaptive{
		User:      lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#171717", Dark: "#E4E4E4"}),
		Assistant: lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#1F2937", Dark: "#D4D4D4"}),
		Muted:     lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#737373", Dark: "#8A8A8A"}),
		Accent:    accent,
		Success:   lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#047857", Dark: "#34D399"}),
		Warning:   lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#B45309", Dark: "#FBBF24"}),
		Danger:    lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#BE123C", Dark: "#FB7185"}),
		Code:      lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#1F2937", Dark: "#E4E4E4"}),
		Spinner:   accent,
	}
}
