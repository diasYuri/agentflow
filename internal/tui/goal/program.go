package goal

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/diasYuri/agentflow/internal/app/goal/observer"
)

// NewProgram returns a tea.Program that drives the goal REPL.
// The caller is expected to read user replies from Model.Done()
// and feed them back into a goal.ResolverTurn callback. The
// caller is also expected to push work-step events into the
// model from a separate goroutine (the orchestrator) via
// Model.PushEvent, or by sending DomainEventMsg to the
// program returned here.
func NewProgram(cfg Config) *tea.Program {
	m := NewModel(cfg)
	return tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion())
}

// NewProgramWithSend is like NewProgram but returns:
//
//   - the tea.Program (caller starts it via Run)
//   - a Model reference (caller reads Done() directly)
//   - a closure that forwards observer.Event values from the
//     orchestrator goroutine into the bubbletea runtime
//     (goroutine-safe: tea.Program.Send is).
//
// The CLI uses the model reference to bridge Model.Done() into
// the orchestrator's ResolverTurn callback.
func NewProgramWithSend(cfg Config) (*tea.Program, Model, func(observer.Event)) {
	m := NewModel(cfg)
	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion())
	send := func(e observer.Event) {
		p.Send(DomainEventMsg(e))
	}
	return p, m, send
}
