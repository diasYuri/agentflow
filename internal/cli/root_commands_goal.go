package cli

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/diasYuri/agentflow/internal/app"
	"github.com/diasYuri/agentflow/internal/app/goal"
	"github.com/diasYuri/agentflow/internal/agentv2"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
	runworkflow "github.com/diasYuri/agentflow/internal/core/runtime"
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
	cmd.Flags().IntVar(&local.goalMaxGenerateTries, "max-generate-retries", 0, "max generator retries on validation failure (default 3)")
	cmd.Flags().BoolVar(&local.goalYes, "yes", false, "auto-accept the orchestrator's plan (skip REPL confirmations)")
	cmd.Flags().StringVar(&local.goalSavePath, "save-workflow", "", "also copy the generated spec to this path")
	cmd.Flags().BoolVar(&local.goalNonInteractive, "non-interactive", false, "skip the REPL; do a single round-trip")
	cmd.Flags().StringVarP(&local.goalFile, "file", "f", "", "read the goal from a file (use '-' for stdin)")
	cmd.Flags().BoolVar(&local.dryRun, "dry-run", false, "generate + validate the spec without launching a run")
	cmd.Flags().StringVar(&local.tag, "tag", "", "run tag (default: 'goal:<slug>')")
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

	// Build the orchestrator. The provider registry is keyed by
	// the same names the runtime uses; the orchestrator picks
	// the entry matching opts.goalOrchestrator.
	registry := app.AgentV2Providers(app.RuntimeOptions{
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

	turn := buildReplTurn(cmd, opts)

	req := goal.Request{
		Goal:               goalText,
		Provider:           opts.goalOrchestrator,
		Model:              opts.goalModel,
		WorkingDir:         opts.workingDir,
		Inputs:             parsedInputs,
		Vars:               vars,
		Tag:                opts.tag,
		MaxRefineRounds:    opts.goalMaxRefineRounds,
		MaxGenerateRetries: opts.goalMaxGenerateTries,
		DryRun:             opts.dryRun,
		SavePath:           opts.goalSavePath,
	}

	res, err := orch.Orchestrate(ctx, req, turn)
	if err != nil {
		// On failure, still print whatever we have so the user
		// can inspect the partial spec.
		printGoalFailure(cmd, res, err)
		return err
	}

	printGoalSuccess(cmd, res, opts)
	return nil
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

// Suppress unused import warnings on toolchains that strip
// unused imports differently.
var (
	_ = agentv2.NoopSink{}
	_ = corerun.SourceGoal
	_ = runworkflow.RunOptions{}
)
