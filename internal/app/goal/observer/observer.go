// Package observer is the neutral seam between the goal
// orchestrator and any UI that wants to render progress. The
// types here are deliberately UI-agnostic so a TUI (or any
// other consumer) can wrap them with timestamps, styling, or
// goroutine plumbing without the orchestrator knowing about
// it.
//
// The package is the single source of truth for the Stage and
// Status enums. The TUI package mirrors these but adds a Time
// field and keeps them stable across re-renders.
package observer

// Stage is a high-level orchestrator phase. The orchestrator
// emits one Event per state transition; the Stage identifies
// which phase the event belongs to.
type Stage string

const (
	// StageRefine is the multi-turn refinement loop.
	StageRefine Stage = "refine"
	// StageGenerate is the spec-generation loop (first attempt
	// plus validation retries).
	StageGenerate Stage = "generate"
	// StageValidate is the structural + plan validation pass
	// run after each generate attempt.
	StageValidate Stage = "validate"
	// StageLaunch is the spec-persistence + use-case hand-off.
	StageLaunch Stage = "launch"
	// StageRun is the run-time execution phase.
	StageRun Stage = "run"
	// StageHeal is the auto self-heal phase. The orchestrator
	// emits a running event on entry, an attempt event per
	// LLM call (mirroring StageGenerate), and an ok/error
	// event on round completion. The TUI renders it the same
	// way it renders any stage event — only the label
	// distinguishes "round N — <strategy>" from a generation
	// attempt.
	StageHeal Stage = "heal"
	// StageDone marks a successful end-to-end orchestration.
	StageDone Stage = "done"
	// StageError marks any failure; the Detail field carries
	// the human-readable error string.
	StageError Stage = "error"
)

// Status is the per-event state. Every phase moves through
// pending → running → ok | error | skipped.
type Status string

const (
	// StatusPending is the initial state; rarely emitted (the
	// orchestrator goes straight to running).
	StatusPending Status = "pending"
	// StatusRunning means the phase is in flight.
	StatusRunning Status = "running"
	// StatusOK means the phase finished successfully.
	StatusOK Status = "ok"
	// StatusError means the phase failed.
	StatusError Status = "error"
	// StatusSkipped means the phase was not executed (e.g. a
	// dry-run skips the launch + run phases).
	StatusSkipped Status = "skipped"
)

// Event is a single work-step line. The orchestrator emits
// these synchronously from its public entry points; consumers
// may wrap them in a channel or call tea.Program.Send to
// dispatch them to a renderer.
type Event struct {
	// Stage identifies the phase the event belongs to.
	Stage Stage
	// Status is the per-event state transition.
	Status Status
	// Label is a short human-readable tag (e.g. "start",
	// "turn 1", "attempt 2", "ok after 3 attempts"). The
	// renderer may use this as a stable identifier.
	Label string
	// Detail is a longer human-readable description (e.g. a
	// validation report, the run id, the error message). The
	// renderer may wrap or truncate it.
	Detail string
	// Attempt is the 1-based attempt counter for stages that
	// loop (generate). Zero for stages that do not loop.
	Attempt int
}

// Observer is the interface the orchestrator uses to publish
// progress. Implementations must be safe to call from the
// orchestrator's goroutine; concurrent fan-out is the
// caller's responsibility.
type Observer interface {
	Observe(Event)
}

// ObserverFunc adapts a plain function to the Observer
// interface. A nil ObserverFunc is a no-op, so callers can
// leave the field unset.
type ObserverFunc func(Event)

// Observe calls f if it is non-nil.
func (f ObserverFunc) Observe(e Event) {
	if f == nil {
		return
	}
	f(e)
}

// Noop is a zero-cost Observer that drops every event. The
// orchestrator uses it as the default when no Observer is
// configured.
type Noop struct{}

// Observe discards e.
func (Noop) Observe(Event) {}

// Recorder is a test helper that appends every event it sees
// to a slice. It is intentionally not safe for concurrent use
// — the orchestrator is single-goroutine, and tests assert
// ordering directly.
type Recorder struct {
	Events []Event
}

// Observe records e in r.Events.
func (r *Recorder) Observe(e Event) {
	r.Events = append(r.Events, e)
}

// Last returns the most recent event, or false if no events
// have been recorded.
func (r *Recorder) Last() (Event, bool) {
	if len(r.Events) == 0 {
		return Event{}, false
	}
	return r.Events[len(r.Events)-1], true
}

// Stages returns the Stage of every recorded event, in order.
// Useful for asserting expected phase sequences in tests.
func (r *Recorder) Stages() []Stage {
	out := make([]Stage, len(r.Events))
	for i, e := range r.Events {
		out[i] = e.Stage
	}
	return out
}

// HasStage reports whether at least one event with the given
// stage was recorded.
func (r *Recorder) HasStage(s Stage) bool {
	for _, e := range r.Events {
		if e.Stage == s {
			return true
		}
	}
	return false
}
