// Package goal hosts the bubbletea-based live REPL for the
// `agentflow goal` command. The package is intentionally split
// into a few small files so each file stays under ~300 lines:
//
//   - events.go     — work-step event types pushed by the orchestrator
//   - keymap.go     — key bindings
//   - model.go      — the tea.Model
//   - program.go    — the tea.Program constructor
//   - spinner.go    — the running-stage indicator
//   - viewport.go   — the conversation + timeline viewports
//   - markdown.go   — the glamour markdown renderer (cached)
//   - huh_form.go   — huh confirmation form (optional)
//
// The layout is three panes (top → bottom): input, conversation,
// and a work-step timeline. The orchestrator drives the model via
// an Observer hook (see goal.Orchestrator.Observer). The CLI glues
// the model to a `goal.ResolverTurn` callback so the textarea's
// submitted message feeds straight back into the orchestrator.
package goal

import (
	"time"

	"github.com/diasYuri/agentflow/internal/app/goal"
	"github.com/diasYuri/agentflow/internal/app/goal/observer"
)

// Stage is a high-level orchestrator phase. The model renders
// events grouped by stage so the user can see at a glance where
// the orchestration is. The values mirror observer.Stage so
// the timeline can render domain events directly.
type Stage = observer.Stage

const (
	StageRefine   = observer.StageRefine
	StageGenerate = observer.StageGenerate
	StageValidate = observer.StageValidate
	StageLaunch   = observer.StageLaunch
	StageRun      = observer.StageRun
	StageDone     = observer.StageDone
	StageError    = observer.StageError
)

// Status is the per-event state.
type Status = observer.Status

const (
	StatusPending = observer.StatusPending
	StatusRunning = observer.StatusRunning
	StatusOK      = observer.StatusOK
	StatusError   = observer.StatusError
	StatusSkipped = observer.StatusSkipped
)

// Event is a single work-step line in the timeline pane. The
// orchestrator pushes one of these for every state transition
// (refine start → question → answer → converged, generate attempt
// N, validate ok / fail, launch ok, run events, done / error).
// The Time field is added by the TUI on receipt; the domain
// observer.Event is untyped and undecorated.
type Event struct {
	Time    time.Time
	Stage   Stage
	Status  Status
	Label   string
	Detail  string
	Attempt int
}

// TurnMsg is delivered to the model by the bubbletea program
// whenever the user submits a new reply from the input pane.
// The CLI's resolver turn adapter consumes the model's reply
// channel and feeds the message back into goal.Orchestrator.
type TurnMsg struct {
	Text string
	Done bool
}

// DomainEventMsg wraps a domain observer.Event so the TUI's
// Update can route it to PushEvent. The CLI's runGoal path
// sends one of these for every observer callback the
// orchestrator fires.
type DomainEventMsg observer.Event

// ChatMsg is pushed by the CLI whenever the orchestrator
// emits a free-form text response (a question, a status
// update). Role is "assistant" (orchestrator), "user"
// (the human at the keyboard — though the model also pushes
// these internally on Submit), or "system" (info banners).
// The text is appended to the unified timeline stream.
type ChatMsg struct {
	Role string
	Text string
}

// ResultMsg is sent exactly once at the end of orchestration
// (success or failure). The model renders a final card into
// the conversation pane.
type ResultMsg struct {
	Result goal.Result
	Err    error
}
