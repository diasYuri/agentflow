package goal

import "github.com/charmbracelet/bubbles/key"

// Keymap is the keybinding set for the goal REPL. Bindings are
// declared up front so the footer can render them from a
// single source of truth.
type Keymap struct {
	Submit   key.Binding
	NewLine  key.Binding
	Cancel   key.Binding
	Quit     key.Binding
	NextPane key.Binding
	PrevPane key.Binding
	Confirm  key.Binding
	Decline  key.Binding
}

// Footer renders the keymap hints in a single muted line
// suitable for the bottom of the View.
func (k Keymap) Footer() string {
	return "enter submit · esc cancel · ctrl+c quit"
}

// DefaultKeymap returns the canonical keymap. Submit/Cancel are
// the only two the user is expected to need day-to-day; the pane
// switches and quit exist to make the layout inspectable during
// development.
func DefaultKeymap() Keymap {
	return Keymap{
		Submit: key.NewBinding(
			key.WithKeys("enter"),
			key.WithHelp("enter", "submit"),
		),
		NewLine: key.NewBinding(
			key.WithKeys("shift+enter", "ctrl+j"),
			key.WithHelp("shift+enter", "new line"),
		),
		Cancel: key.NewBinding(
			key.WithKeys("esc"),
			key.WithHelp("esc", "cancel"),
		),
		Quit: key.NewBinding(
			key.WithKeys("ctrl+c"),
			key.WithHelp("ctrl+c", "quit"),
		),
		NextPane: key.NewBinding(
			key.WithKeys("tab"),
			key.WithHelp("tab", "next pane"),
		),
		PrevPane: key.NewBinding(
			key.WithKeys("shift+tab"),
			key.WithHelp("shift+tab", "prev pane"),
		),
		Confirm: key.NewBinding(
			key.WithKeys("y"),
			key.WithHelp("y", "yes"),
		),
		Decline: key.NewBinding(
			key.WithKeys("n"),
			key.WithHelp("n", "no"),
		),
	}
}
