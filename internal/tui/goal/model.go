package goal

import (
	"time"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/diasYuri/agentflow/internal/app/goal/observer"
	"github.com/diasYuri/agentflow/internal/tui/theme"
)

// Pane identifies one of the layout regions.
type Pane int

const (
	PaneInput Pane = iota
	PaneTimeline
)

// Config is the construction-time configuration for the goal model.
// All fields are optional; sane defaults are used when nil/zero.
type Config struct {
	Theme      *theme.Adaptive
	Width      int
	Height     int
	Keymap     *Keymap
	Now        func() time.Time
	SubmitText string
}

// entryKind identifies the kind of a timeline entry. The
// unified timeline interleaves stage events, chat messages,
// and the final result card; each entry knows its kind so the
// renderer can pick the right glyph and style.
type entryKind int

const (
	// entryStage is an orchestrator phase event (refine
	// start/ok, generate start/attempt/ok, validate, launch,
	// run, done, error).
	entryStage entryKind = iota
	// entryConv is a free-form chat line (user or assistant
	// text). The role field carries "user" or "assistant".
	entryConv
	// entryResult is the terminal card pushed when the
	// orchestrator returns. It carries the formatted
	// summary and the error (or nil on success).
	entryResult
)

// entry is a single line in the unified timeline. Append
// order is the render order; the renderer formats each entry
// using its kind.
type entry struct {
	time   time.Time
	kind   entryKind
	stage  observer.Stage  // entryStage only
	status observer.Status // entryStage only
	label  string          // entryStage only
	detail string          // entryStage only; short annotation, never chat text
	role   string          // entryConv only: "user" | "assistant" | "system"
	text   string          // entryConv | entryResult
	err    error           // entryResult only
}

// Model is the bubbletea model for the goal REPL. It owns the
// input field, a single timeline viewport, and a unified
// entries slice. The orchestrator drives the timeline from a
// separate goroutine via DomainEventMsg, ChatMsg, and
// ResultMsg; the user drives it via the input field.
type Model struct {
	cfg     Config
	keymap  Keymap
	theme   theme.Adaptive
	input   textinput.Model
	stream  viewport.Model
	entries []entry
	md      *markdownRenderer
	spinner spinner.Model

	// running is the stage that the most recent running
	// event belongs to. It is set to "" when no stage is
	// running.
	running observer.Stage
	// runningIdx is the index in m.entries of the entry
	// that should display the live spinner. It is set to -1
	// when no entry is live. We track by index (not just
	// stage) because the orchestrator emits multiple
	// running events for the same stage — refine turn 1
	// asking, turn 1 reply, turn 2 asking, ... — and only
	// the most recent one should show the spinner.
	runningIdx int
	// needsAnswer is true when the orchestrator is waiting
	// for the user's input (the most recent running event
	// has an "asking" label). The View uses this to
	// highlight the input area so the user can see at a
	// glance that a response is required.
	needsAnswer bool
	quitting    bool
	done        chan TurnMsg
}

// NewModel constructs a Model with sensible defaults. The
// caller can override width / height via Config; the textarea
// sizes itself to fit the input pane.
func NewModel(cfg Config) Model {
	if cfg.Theme == nil {
		t := theme.Default()
		cfg.Theme = &t
	}
	if cfg.Keymap == nil {
		km := DefaultKeymap()
		cfg.Keymap = &km
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Width <= 0 {
		cfg.Width = 80
	}
	if cfg.Height <= 0 {
		cfg.Height = 24
	}

	in := textinput.New()
	in.Placeholder = cfg.SubmitText
	if in.Placeholder == "" {
		in.Placeholder = "ask, answer, or /cancel"
	}
	// The textinput renders its own prompt with a separator
	// before the cursor. We use a single-line input because
	// the goal REPL expects short answers, and the multi-
	// line textarea was rendering the prompt character on
	// every visible line (producing multiple "❯" rows).
	in.Prompt = "❯ "
	in.SetValue("")
	in.CharLimit = 0 // no limit; we trust the orchestrator to handle long inputs
	in.Focus()

	m := Model{
		cfg:     cfg,
		keymap:  *cfg.Keymap,
		theme:   *cfg.Theme,
		input:   in,
		stream:  newViewport(),
		spinner: newSpinner(),
		md:      newMarkdownRenderer(0),
		done:    make(chan TurnMsg, 1),
	}
	m.relayout(cfg.Width, cfg.Height)
	return m
}

// Done returns the channel the CLI reads user replies from.
// The bubbletea program sends a single TurnMsg per submit.
func (m Model) Done() <-chan TurnMsg { return m.done }

// Init starts the spinner tick so the running-stage indicator
// animates from the first frame. The textinput manages its
// own cursor blink; we don't need to call it here.
func (m Model) Init() tea.Cmd {
	return m.spinner.Tick
}

// pushEntry appends a single entry to the timeline and
// refreshes the viewport. The Time is stamped from cfg.Now if
// unset. It is safe to call from any goroutine; the bubbletea
// runtime guarantees Update is serialized.
func (m *Model) pushEntry(e entry) {
	if e.time.IsZero() {
		e.time = m.cfg.Now()
	}
	m.entries = append(m.entries, e)
	m.refreshStream()
}

// refreshStream re-renders the timeline viewport from the
// current entries slice and auto-scrolls to the bottom.
func (m *Model) refreshStream() {
	m.stream.SetContent(m.renderEntries())
	m.stream.GotoBottom()
}

// SetSize updates the layout dimensions. Called from tea.WindowSizeMsg.
func (m *Model) SetSize(w, h int) {
	m.relayout(w, h)
}

// relayout recalculates the timeline viewport size, the
// markdown render width, and the input width. The layout is:
// header (1) + timeline (fill) + input (1) + footer (1).
// The input is a single line, so we only need 1 row for it
// instead of the 3 a textarea would consume.
func (m *Model) relayout(w, h int) {
	m.cfg.Width = w
	m.cfg.Height = h

	const inputRows = 1
	const footerRows = 1
	streamH := h - inputRows - footerRows
	if streamH < 2 {
		streamH = 2
	}

	m.stream.Width = w
	m.stream.Height = streamH
	// textinput is a single line; set its width to the full
	// terminal width so long inputs scroll horizontally.
	m.input.Width = w

	mdWidth := w
	if mdWidth < 20 {
		mdWidth = 20
	}
	m.md.SetWidth(mdWidth)
	m.refreshStream()
}

// Update is the bubbletea update entry point. It routes
// domain events into pushEntry, the spinner tick into the
// spinner's own update, and key presses into the focused
// pane (currently the input textarea) or the global keymap.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.SetSize(msg.Width, msg.Height)
		return m, nil

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		// Repaint the timeline so the spinner glyph advances.
		m.refreshStream()
		return m, cmd

	case DomainEventMsg:
		ev := observer.Event(msg)
		// Promote any prior running entry to ok so the
		// spinner only ever appears on the most recent
		// running event. The orchestrator emits several
		// running events for the same stage (refine turn 1
		// asking, turn 1 reply, turn 2 asking, ...); each
		// new one implicitly closes the previous one. We
		// mark them ok here rather than at the orchestrator
		// so the orchestrator stays single-responsibility
		// and the timeline logic stays in the renderer.
		for i := len(m.entries) - 1; i >= 0; i-- {
			if m.entries[i].kind == entryStage &&
				m.entries[i].status == observer.StatusRunning {
				m.entries[i].status = observer.StatusOK
				break
			}
		}
		m.pushEntry(entry{
			kind:   entryStage,
			stage:  ev.Stage,
			status: ev.Status,
			label:  ev.Label,
			detail: ev.Detail,
		})
		switch ev.Status {
		case observer.StatusRunning:
			m.running = ev.Stage
			m.runningIdx = len(m.entries) - 1
			// Highlight the input when the orchestrator
			// is waiting for the user. We detect the
			// "asking" pattern in the label; if the
			// orchestrator adds more waiting states
			// later, extend liveAskingForInput in view.go.
			m.needsAnswer = needsAnswerFromLabel(ev.Label)
		case observer.StatusOK, observer.StatusError, observer.StatusSkipped:
			if m.running == ev.Stage {
				m.running = ""
			}
			m.runningIdx = -1
			// Any non-running event from the active stage
			// means the orchestrator is no longer waiting
			// on the user.
			m.needsAnswer = false
		}
		return m, nil

	case ChatMsg:
		if msg.Text == "" {
			return m, nil
		}
		m.pushEntry(entry{kind: entryConv, role: msg.Role, text: msg.Text})
		return m, nil

	case ResultMsg:
		text := formatResultMsg(msg)
		m.pushEntry(entry{kind: entryResult, text: text, err: msg.Err})
		return m, nil

	case tea.KeyMsg:
		switch {
		case key.Matches(msg, m.keymap.Quit):
			m.quitting = true
			return m, tea.Quit
		case key.Matches(msg, m.keymap.Cancel):
			select {
			case m.done <- TurnMsg{Done: true}:
			default:
			}
			m.quitting = true
			return m, tea.Quit
		case key.Matches(msg, m.keymap.Submit):
			text := m.input.Value()
			m.input.Reset()
			if text == "" {
				return m, nil
			}
			m.pushEntry(entry{kind: entryConv, role: "user", text: text})
			select {
			case m.done <- TurnMsg{Text: text}:
			default:
			}
			return m, nil
		}
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		return m, cmd
	}
	return m, nil
}

// View renders the unified layout: header, timeline viewport,
// input textarea, footer. The input area's background shifts
// to a stronger color when the orchestrator is waiting on
// the user (m.needsAnswer), so the user can see at a glance
// that a response is required.
func (m Model) View() string {
	if m.quitting {
		return ""
	}
	header := m.theme.Accent.Render("agentflow goal") +
		" " + m.theme.Muted.Render(subtitle(m.cfg.Width))
	footer := m.theme.Muted.Render(m.keymap.Footer())
	return lipgloss.JoinVertical(lipgloss.Left,
		header,
		m.stream.View(),
		m.renderInput(),
		footer,
	)
}

// renderInput returns the input row, with a stronger style
// when the user must answer. The textarea's own Prompt
// field ("❯ ") is rendered as part of m.input.View(), so
// we just wrap the whole row in the chosen style.
func (m Model) renderInput() string {
	if m.needsAnswer {
		// Accent on dark, deep purple on light. The
		// background of the textarea comes from the
		// focused style; we set it here so the prompt
		// bar stands out.
		style := m.theme.Assistant.
			Background(m.theme.User.GetForeground())
		return style.Render(m.input.View())
	}
	return m.theme.User.Render(m.input.View())
}
