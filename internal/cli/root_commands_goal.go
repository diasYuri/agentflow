package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/google/uuid"
	"github.com/spf13/cobra"

	maestrogoal "github.com/diasYuri/agentflow/internal/adapters/maestro/goal"
	maestrosqlite "github.com/diasYuri/agentflow/internal/adapters/maestro/sqlite"
	"github.com/diasYuri/agentflow/internal/agentv2"
	"github.com/diasYuri/agentflow/internal/app/goal"
	"github.com/diasYuri/agentflow/internal/app/goal/observer"
	appmaestro "github.com/diasYuri/agentflow/internal/app/maestro"
	"github.com/diasYuri/agentflow/internal/bootstrap"
	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
	runworkflow "github.com/diasYuri/agentflow/internal/core/runtime"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
	"github.com/diasYuri/agentflow/internal/daemon"
	tuigoal "github.com/diasYuri/agentflow/internal/tui/goal"
	"github.com/diasYuri/agentflow/internal/workflowctl/inputs"
)

// newGoalCommand builds the `agentflow goal` cobra command. The
// command accepts a free-form goal as its first positional arg
// (or via -f/--file for a multi-line goal from disk) and drives
// the goal orchestrator end-to-end: refine, generate, validate,
// launch.
//
// Default behavior: REPL when stdin is a TTY, single-turn with
// auto-accept when not. Use --yes to force auto-accept even in
// the REPL; use --non-interactive to force single-turn even in
// a TTY. Use --dry-run to generate + validate the spec without
// launching a run.
func newGoalCommand(opts *options) *cobra.Command {
	local := *opts
	cmd := &cobra.Command{
		Use:   "goal [goal text]",
		Short: "Generate and run a workflow from a free-form goal",
		Long: `Generate and run a workflow from a free-form goal.

agentflow goal refines the goal through a multi-turn conversation with
an orchestration agent (pi v2 by default), generates a workflow.Spec
in memory, persists it under the dynamic-runs directory, and hands
it off to the regular runtime for execution.

Examples:
  agentflow goal "fix the auth bug in cmd/server"
  agentflow goal -f goal.md
  agentflow goal "summarize the README" --non-interactive --yes
  agentflow goal "build a tiny test" --orchestrator fake --dry-run`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runGoal(cmd, args, &local)
		},
	}
	addCommonFlags(cmd, &local)
	cmd.Flags().StringVar(&local.goalOrchestrator, "orchestrator", "pi", "orchestrator agent provider (pi, claude, codex, opencode, fake)")
	cmd.Flags().StringVar(&local.goalModel, "model", "", "model for the orchestrator (provider default if empty)")
	cmd.Flags().IntVar(&local.goalMaxRefineRounds, "max-refine-rounds", 0, "max refinement turns (default 5)")
	cmd.Flags().IntVar(&local.goalMaxRefineQuestions, "max-refine-questions", 0, "max user-visible questions the orchestrator may ask (default 1, -1 disables the cap)")
	cmd.Flags().IntVar(&local.goalMaxGenerateTries, "max-generate-retries", 0, "max generator retries on validation failure (default 3)")
	cmd.Flags().IntVar(&local.goalMaxHealRounds, "max-heal-rounds", 0, "max self-heal rounds after a failed run (default 2, -1 disables)")
	cmd.Flags().BoolVar(&local.goalHeal, "heal", true, "auto self-heal failed runs (--no-heal to disable)")
	cmd.Flags().BoolVar(&local.goalYes, "yes", false, "auto-accept the orchestrator's plan (skip REPL confirmations)")
	cmd.Flags().StringVar(&local.goalSavePath, "save-workflow", "", "also copy the generated spec to this path")
	cmd.Flags().BoolVar(&local.goalNonInteractive, "non-interactive", false, "skip the REPL; do a single round-trip")
	cmd.Flags().StringVarP(&local.goalFile, "file", "f", "", "read the goal from a file (use '-' for stdin)")
	cmd.Flags().BoolVar(&local.dryRun, "dry-run", false, "generate + validate the spec without launching a run")
	cmd.Flags().StringVar(&local.tag, "tag", "", "run tag (default: 'goal:<slug>')")
	cmd.Flags().BoolVar(&local.goalWatch, "watch", false, "after launching, tail the run to completion (default: launch and exit)")
	return cmd
}

// runGoal is the RunE for the `goal` command. It resolves the
// goal text (positional arg, -f file, or stdin), builds the
// orchestrator with the right provider + use case, and drives
// the multi-turn REPL.
func runGoal(cmd *cobra.Command, args []string, opts *options) error {
	ctx := cmd.Context()

	goalText, err := resolveGoalText(cmd, args, opts)
	if err != nil {
		return err
	}
	if strings.TrimSpace(goalText) == "" {
		return fmt.Errorf("goal is required (pass it as an argument, via -f <file>, or pipe via stdin)")
	}

	parsedInputs, err := inputs.Parse(opts.inputs, opts.inputJSON)
	if err != nil {
		return err
	}
	vars, err := inputs.ParseVars(opts.vars)
	if err != nil {
		return err
	}

	uc, err := buildUseCase(opts)
	if err != nil {
		return fmt.Errorf("build use case: %w", err)
	}

	runRoot, err := resolveRunRoot(opts)
	if err != nil {
		return fmt.Errorf("resolve run root: %w", err)
	}
	scope, err := resolveWorkspaceContext(ctx, opts)
	if err != nil {
		return err
	}
	if scope.WorkspaceID != coreworkspace.DefaultWorkspaceID {
		runRoot = filepath.Join(filepath.Dir(runRoot), "workspaces", string(scope.WorkspaceID), "runs")
	}

	// Build the orchestrator. The provider registry is keyed by
	// the same names the runtime uses; the orchestrator picks
	// the entry matching opts.goalOrchestrator.
	registry := bootstrap.AgentV2Providers(bootstrap.RuntimeOptions{
		CodexPath:        opts.codexPath,
		ClaudePath:       opts.claudePath,
		PiPath:           opts.piPath,
		OpencodePath:     opts.opencodePath,
		FakeProviderPath: opts.fakeProviderPath,
	})
	orch := &goal.Orchestrator{
		ProviderRegistry: registry,
		DefaultProvider:  opts.goalOrchestrator,
		Resolver:         &goal.Resolver{},
		Generator:        &goal.Generator{},
		Validator:        &goal.Validator{},
		Launcher: &goal.Launcher{
			UseCase: uc,
			RunRoot: runRoot,
			Now:     func() time.Time { return time.Now() },
		},
	}

	// Wire the healer unless the user disabled it
	// (--no-heal) or set the budget to a negative value.
	// The healer holds its own daemon client; the
	// orchestrator stays decoupled from the daemon. The
	// empty socket path lets daemon.NewClient fall back to
	// DefaultConfig().SocketPath, which honors the
	// AGENTFLOW_SOCKET env var.
	if opts.goalHeal && opts.goalMaxHealRounds >= 0 {
		daemonFullClient := daemon.NewClient("")
		orch.Healer = &goal.Healer{
			Daemon: newGoalHealerDaemonClient(""),
		}
		// The daemon-supervised heal path: when the
		// daemon is reachable, the orchestrator
		// enrolls the heal job there and exits; the
		// daemon's HealSupervisor runs the heal in
		// the background. When the daemon is
		// unreachable, the enroller returns an
		// error and the orchestrator falls back to
		// the in-process Healer. The enroller
		// performs a quick probe (DaemonStatus) so
		// we don't block on a missing socket.
		orch.DaemonHealEnroller = &cliDaemonHealEnroller{
			client:   daemonFullClient,
			provider: opts.goalOrchestrator,
			model:    opts.goalModel,
		}
	}

	req := goal.Request{
		Workspace:          scope,
		Goal:               goalText,
		Provider:           opts.goalOrchestrator,
		Model:              opts.goalModel,
		WorkingDir:         opts.workingDir,
		Inputs:             parsedInputs,
		Vars:               vars,
		Tag:                opts.tag,
		MaxRefineRounds:    opts.goalMaxRefineRounds,
		MaxRefineQuestions: opts.goalMaxRefineQuestions,
		MaxGenerateRetries: opts.goalMaxGenerateTries,
		MaxHealRounds:      opts.goalMaxHealRounds,
		DryRun:             opts.dryRun,
		SavePath:           opts.goalSavePath,
	}
	maestroStore, err := maestrosqlite.Open(ctx, filepath.Join(filepath.Dir(runRoot), "maestro.sqlite"))
	if err != nil {
		return fmt.Errorf("open maestro store: %w", err)
	}
	defer maestroStore.Close()
	harness, err := appmaestro.NewService(maestroStore, maestrogoal.LegacyPlanner{}, nil, nil, uuid.NewString, time.Now)
	if err != nil {
		return fmt.Errorf("configure maestro harness: %w", err)
	}
	facade := maestrogoal.Facade{
		Harness:  harness,
		Goal:     orch,
		Scope:    scope,
		Actor:    coremaestro.Actor{ID: "agentflow-goal", Kind: coremaestro.ActorService},
		Provider: opts.goalOrchestrator,
	}

	// Decide between the bubbletea TUI and the plain REPL. The
	// TUI auto-launches when both stdin and stdout are TTYs and
	// neither --yes nor --non-interactive is set; everything
	// else uses the plain REPL or skips REPL entirely.
	if useTUI(cmd, opts) {
		return runGoalTUI(ctx, cmd, opts, orch, facade, req)
	}
	turn := buildReplTurn(cmd, opts)
	res, err := facade.Orchestrate(ctx, req, turn)
	if err != nil {
		// On failure, still print whatever we have so the user
		// can inspect the partial spec.
		printGoalFailure(cmd, res, err)
		return err
	}

	printGoalSuccess(cmd, res, opts)

	// Optional: tail the run to completion when --watch
	// is set. The default behavior (without --watch) is
	// to print the run id and exit; the daemon's
	// HealSupervisor continues the lifecycle in the
	// background. --watch turns the goal command into a
	// short-lived run-follower: poll the daemon's
	// WorkflowStatus until the run reaches a terminal
	// state, printing a one-line progress update each
	// tick.
	if opts.goalWatch && res.RunID != "" {
		return runGoalWatch(ctx, cmd, res.RunID)
	}
	return nil
}

// runGoalWatch polls the daemon's WorkflowStatus until
// the run reaches a terminal state. The implementation
// is intentionally simple: one line per status change
// (not per tick) so the user gets a clean timeline.
// Polling cadence is the existing workflowWatchInterval
// (5s). The function returns nil on terminal success
// and a non-nil error only when the daemon becomes
// unreachable mid-tail — recoverable failures (the
// daemon is temporarily slow) just print a warning and
// continue.
func runGoalWatch(ctx context.Context, cmd *cobra.Command, runID string) error {
	dc := daemon.NewClient("")
	w := cmd.OutOrStdout()
	fmt.Fprintf(w, "[watch] tailing run %q — Ctrl+C to exit\n", runID)
	last := ""
	ticker := time.NewTicker(workflowWatchInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
		status, err := dc.WorkflowStatus(ctx, runID)
		if err != nil {
			// Daemon went away mid-tail. Print a
			// warning and continue; if it comes
			// back, the next tick succeeds.
			if last != "unreachable" {
				fmt.Fprintf(w, "[watch] daemon unreachable: %v\n", err)
				last = "unreachable"
			}
			continue
		}
		run := status.Run
		line := fmt.Sprintf("%s %s", run.Status, run.PauseReason)
		if line != last {
			fmt.Fprintf(w, "[watch] %s\n", line)
			last = line
		}
		if isGoalTerminalStatus(run.Status) {
			fmt.Fprintf(w, "[watch] run %q reached terminal state %s\n", runID, run.Status)
			return nil
		}
	}
}

// isGoalTerminalStatus mirrors the corerun.RunStatus
// check from the healer's dispatch table. RunSuccess
// is the only happy path; everything else is terminal
// (RunFailed, RunPaused, RunCancelled,
// RunWaitingApproval).
func isGoalTerminalStatus(s corerun.RunStatus) bool {
	switch s {
	case corerun.RunSuccess, corerun.RunFailed, corerun.RunPaused, corerun.RunCancelled, corerun.RunWaitingApproval:
		return true
	default:
		return false
	}
}

// resolveGoalText returns the goal text in priority order:
// 1. -f / --file (path or "-" for stdin)
// 2. Positional argument
// 3. Stdin, if it's not a TTY (piped input)
func resolveGoalText(cmd *cobra.Command, args []string, opts *options) (string, error) {
	if opts.goalFile != "" {
		if opts.goalFile == "-" {
			data, err := io.ReadAll(cmd.InOrStdin())
			if err != nil {
				return "", fmt.Errorf("read goal from stdin: %w", err)
			}
			return string(data), nil
		}
		data, err := os.ReadFile(opts.goalFile)
		if err != nil {
			return "", fmt.Errorf("read goal from %s: %w", opts.goalFile, err)
		}
		return string(data), nil
	}
	if len(args) > 0 {
		return strings.Join(args, " "), nil
	}
	// Fallback: piped stdin.
	if f, ok := cmd.InOrStdin().(*os.File); ok {
		if !isTerminal(f) {
			data, err := io.ReadAll(f)
			if err != nil {
				return "", fmt.Errorf("read goal from stdin: %w", err)
			}
			text := strings.TrimSpace(string(data))
			if text != "" {
				return text, nil
			}
		}
	}
	return "", nil
}

// isTerminal reports whether f is a terminal. We use the
// stat-based heuristic so this works without importing
// golang.org/x/term.
func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}

// useTUI reports whether the bubbletea TUI should be launched
// instead of the plain REPL. The TUI auto-launches when:
//
//   - stdin is a TTY (so the user can type into the textarea)
//   - stdout is a TTY (bubbletea cannot render to a pipe)
//   - neither --yes nor --non-interactive is set (those flags
//     mean "single round-trip without a REPL")
//
// The TUI is opt-out via `</dev/null` or by piping stdout, no
// extra flag needed. This matches the convention of `gh`,
// `kubectl`, and similar CLIs.
func useTUI(cmd *cobra.Command, opts *options) bool {
	if opts.goalNonInteractive || opts.goalYes {
		return false
	}
	if f, ok := cmd.InOrStdin().(*os.File); ok && f != nil {
		if !isTerminal(f) {
			return false
		}
	} else {
		return false
	}
	if f, ok := cmd.OutOrStdout().(*os.File); ok && f != nil {
		if !isTerminal(f) {
			return false
		}
	} else {
		return false
	}
	return true
}

// runGoalTUI is the TUI branch of runGoal. It builds a
// bubbletea program, wires the orchestrator's Observer through
// a channel into the program, and bridges Model.Done() to the
// orchestrator's ResolverTurn callback.
func runGoalTUI(ctx context.Context, cmd *cobra.Command, opts *options, orch *goal.Orchestrator, runner maestrogoal.Runner, req goal.Request) error {
	program, model, send := tuigoal.NewProgramWithSend(tuigoal.Config{})

	// Wrap the orchestrator's observer so events from a
	// separate goroutine get pushed into the bubbletea
	// runtime. tea.Program.Send is goroutine-safe.
	orch.Observer = observer.ObserverFunc(func(e observer.Event) {
		send(e)
	})

	// Build the TUI-aware turn callback. It pushes the
	// orchestrator's text into the conversation pane and
	// blocks on the model's Done() channel until the user
	// submits a reply (or hits Esc to abort).
	turn := buildTuiTurn(program, model)

	// Run the orchestrator on a goroutine so the bubbletea
	// event loop can drive the UI while orchestration blocks
	// on the LLM.
	type orchestrateResult struct {
		res goal.Result
		err error
	}
	resultCh := make(chan orchestrateResult, 1)
	go func() {
		res, err := runner.Orchestrate(ctx, req, turn)
		resultCh <- orchestrateResult{res: res, err: err}
	}()

	// Start the bubbletea UI; it returns when the program
	// quits (user hits Esc/Ctrl+C, or we send a quit below).
	_, runErr := program.Run()

	// Wait for the orchestrator to finish. It might already be
	// done, or it might be blocked on turn() — the user has
	// already quit, so we accept whatever result lands first.
	var res goal.Result
	var orchErr error
	select {
	case r := <-resultCh:
		res, orchErr = r.res, r.err
	case <-time.After(5 * time.Second):
		// Orchestrator is stuck. Don't hang the process.
		orchErr = fmt.Errorf("orchestrator did not finish after UI quit")
	}

	// Always render the final result to the non-TUI writer so
	// the user gets a copy in the surrounding shell. This is
	// in addition to the in-TUI result card.
	if orchErr != nil {
		printGoalFailure(cmd, res, orchErr)
	} else {
		printGoalSuccess(cmd, res, opts)
	}
	if runErr != nil && runErr != tea.ErrProgramKilled {
		// bubbletea returns ErrProgramKilled on a clean quit;
		// anything else is a real error worth surfacing.
		return runErr
	}
	return nil
}

// buildTuiTurn returns a ResolverTurn that pushes the
// orchestrator's text into the conversation pane via
// tea.Program.Send and blocks on Model.Done() until the user
// submits a reply. The Done flag in the TurnMsg propagates
// from the textarea's Esc / Cancel binding.
func buildTuiTurn(program *tea.Program, model tuigoal.Model) goal.ResolverTurn {
	done := model.Done()
	return func(out goal.TurnOutput) (goal.TurnInput, error) {
		// Push the orchestrator's response into the
		// unified timeline so the user can see it.
		if out.Text != "" {
			program.Send(tuigoal.ChatMsg{Role: "assistant", Text: out.Text})
		}
		// Block until the user submits. Model.Done() returns
		// a channel that fires once per submit.
		tm := <-done
		return goal.TurnInput{UserMessage: tm.Text, Done: tm.Done}, nil
	}
}

// buildReplTurn returns the ResolverTurn callback the CLI uses
// to drive the multi-turn loop. In non-interactive mode (or
// when --yes is set) it auto-accepts every turn with no user
// input, which is the "do a single round-trip" mode documented
// in the plan. Otherwise it prints the orchestrator's response
// to stdout and reads a single line from stdin as the reply.
func buildReplTurn(cmd *cobra.Command, opts *options) goal.ResolverTurn {
	nonInteractive := opts.goalNonInteractive || opts.goalYes
	return func(out goal.TurnOutput) (goal.TurnInput, error) {
		if nonInteractive {
			// Print the orchestrator's text so the user can
			// see what happened, then return no input. The
			// resolver will loop again and the orchestrator
			// will converge.
			if out.Text != "" {
				fmt.Fprintln(cmd.OutOrStdout(), out.Text)
			}
			return goal.TurnInput{UserMessage: ""}, nil
		}
		if out.Text != "" {
			fmt.Fprintln(cmd.OutOrStdout())
			fmt.Fprintln(cmd.OutOrStdout(), out.Text)
		}
		if !out.NeedsUserInput {
			// Non-question response: read a single line, but
			// allow the user to just press Enter to continue.
			fmt.Fprint(cmd.OutOrStdout(), "\n> ")
			line, err := readLine(cmd.InOrStdin())
			if err != nil {
				return goal.TurnInput{}, err
			}
			if isAbortCommand(line) {
				return goal.TurnInput{Done: true}, nil
			}
			return goal.TurnInput{UserMessage: line}, nil
		}
		// Question response: prompt and read.
		fmt.Fprint(cmd.OutOrStdout(), "\n> ")
		line, err := readLine(cmd.InOrStdin())
		if err != nil {
			return goal.TurnInput{}, err
		}
		if isAbortCommand(line) {
			return goal.TurnInput{Done: true}, nil
		}
		return goal.TurnInput{UserMessage: line}, nil
	}
}

func readLine(r io.Reader) (string, error) {
	scanner := bufio.NewScanner(r)
	if !scanner.Scan() {
		if err := scanner.Err(); err != nil {
			return "", err
		}
		return "", io.EOF
	}
	return strings.TrimSpace(scanner.Text()), nil
}

func isAbortCommand(line string) bool {
	switch strings.ToLower(line) {
	case "cancel", "stop", "quit", "exit", "q":
		return true
	}
	return false
}

// printGoalSuccess prints a human-readable summary of a
// successful orchestration. Format mirrors the existing
// `agentflow run` output where reasonable.
func printGoalSuccess(cmd *cobra.Command, res goal.Result, opts *options) {
	w := cmd.OutOrStdout()
	fmt.Fprintln(w)
	if res.Refined != nil {
		fmt.Fprintf(w, "[i] Goal refined: %s\n", res.Refined.Title)
		if res.Refined.Scope != "" {
			fmt.Fprintf(w, "    Scope: %s\n", res.Refined.Scope)
		}
		if len(res.Refined.Assumptions) > 0 {
			fmt.Fprintln(w, "    Assumptions:")
			for _, a := range res.Refined.Assumptions {
				fmt.Fprintf(w, "      - %s\n", a)
			}
		}
		if len(res.Refined.AcceptanceCriteria) > 0 {
			fmt.Fprintln(w, "    Acceptance criteria:")
			for _, a := range res.Refined.AcceptanceCriteria {
				fmt.Fprintf(w, "      - %s\n", a)
			}
		}
	}
	fmt.Fprintf(w, "[i] Workflow generated (%d nodes, %d generate attempts, %d refine turns).\n",
		len(res.Spec.Nodes), res.GenerateAttempts, res.Turns)
	fmt.Fprintf(w, "    Spec: %s\n", res.SpecPath)
	if res.RunID != "" {
		fmt.Fprintf(w, "[run] %s started.  Run dir: %s\n", res.RunID, res.RunDir)
		fmt.Fprintln(w, "    Use `agentflow workflow status "+res.RunID+"` to check progress.")
	}
}

func printGoalFailure(cmd *cobra.Command, res goal.Result, err error) {
	w := cmd.OutOrStdout()
	fmt.Fprintln(w)
	fmt.Fprintf(w, "[!] Goal orchestration failed: %v\n", err)
	if res.SpecPath != "" {
		fmt.Fprintf(w, "    Partial spec: %s\n", res.SpecPath)
	}
	if res.Spec != nil {
		fmt.Fprintf(w, "    Spec name: %s (%d nodes)\n", res.Spec.Name, len(res.Spec.Nodes))
	}
}

// resolveRunRoot returns the on-disk root the launcher should
// use for dynamic runs. Defaults to the same place the daemon
// (and use case) writes to: ~/.agentflow/runs.
func resolveRunRoot(opts *options) (string, error) {
	// The run repo's default is ~/.agentflow/runs. The
	// launcher will append "dynamic/<runID>" so we do not
	// include the subdir here.
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".agentflow", "runs"), nil
}

// cliDaemonHealEnroller is the CLI-side implementation
// of goal.DaemonHealEnroller. It probes the daemon
// briefly (WorkflowStatus) to confirm the socket is
// reachable, then POSTs a RegisterHealJob so the
// daemon's HealSupervisor can run the heal in a
// separate goroutine, surviving the goal process exit.
// When the probe fails (daemon offline, socket
// missing), the enroller returns an error and the
// orchestrator falls back to the in-process Healer.
//
// The enroller holds a full *daemon.Client (not the
// narrow goalHealerDaemonClient) because the heal
// enrollment needs the RegisterHealJob method, which
// is not in the narrow healer interface. The narrow
// interface is still used by the Healer itself.
type cliDaemonHealEnroller struct {
	client   *daemon.Client
	provider string
	model    string
}

// EnrollHeal POSTs the heal job to the daemon. The
// implementation:
//  1. Probes WorkflowStatus to confirm the daemon is
//     reachable. Probe failure → return an error so
//     the orchestrator falls back to the in-process
//     heal.
//  2. Builds a daemon.HealJob from the request and
//     the just-launched result.
//  3. POSTs /v1/heal-jobs via the daemon client.
//
// The probe is intentionally cheap (one round trip)
// so the CLI does not block on a slow daemon. A
// non-nil error from the probe short-circuits the
// rest.
func (e *cliDaemonHealEnroller) EnrollHeal(req goal.Request, res *goal.Result) error {
	if res == nil || res.RunID == "" {
		return fmt.Errorf("cliDaemonHealEnroller: empty run id")
	}
	// Quick probe via WorkflowStatus. We use a
	// tight context so a missing socket does not
	// block the fallback path.
	probeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	runStatus, err := e.client.WorkflowStatus(probeCtx, res.RunID)
	if err != nil {
		return fmt.Errorf("daemon unavailable: %w", err)
	}
	// Build the heal job. The daemon's HealJob
	// type is the on-disk marker shape; we mirror
	// it from the request and the just-launched
	// result.
	refined := res.Refined
	goalText := req.Goal
	maxRounds := req.MaxHealRounds
	if maxRounds == 0 {
		maxRounds = 2
	}
	job := daemon.HealJob{
		Version:         1,
		RunID:           res.RunID,
		WorkspaceID:     runStatus.Run.WorkspaceID,
		ProjectID:       runStatus.Run.ProjectID,
		GoalText:        goalText,
		RefinedSummary:  refined,
		MaxRounds:       maxRounds,
		Provider:        e.provider,
		Model:           e.model,
		CreatedAt:       time.Now().UTC().Format(time.RFC3339),
		Status:          daemon.HealJobStatusPending,
		Attempts:        0,
		LastAttemptedAt: "",
	}
	if _, err := e.client.RegisterHealJob(probeCtx, job); err != nil {
		return fmt.Errorf("register heal job: %w", err)
	}
	return nil
}

// Suppress unused import warnings on toolchains that strip
// unused imports differently.
var (
	_ = agentv2.NoopSink{}
	_ = corerun.SourceGoal
	_ = runworkflow.RunOptions{}
)
