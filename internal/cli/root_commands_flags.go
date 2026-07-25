package cli

import (
	"github.com/spf13/cobra"

	"github.com/diasYuri/agentflow/internal/bootstrap"
	runworkflow "github.com/diasYuri/agentflow/internal/core/runtime"
	"github.com/diasYuri/agentflow/internal/workflowctl/paths"
)

func addCommonFlags(cmd *cobra.Command, opts *options) {
	cmd.Flags().StringArrayVar(&opts.inputs, "input", nil, "workflow input key=value, repeatable")
	cmd.Flags().StringVar(&opts.inputJSON, "input-json", "", "JSON file with workflow inputs")
	cmd.Flags().StringArrayVar(&opts.vars, "var", nil, "workflow var override key=value, repeatable")
	cmd.Flags().IntVar(&opts.maxConcurrency, "max-concurrency", 0, "override execution.max_concurrency")
	cmd.Flags().StringVar(&opts.workingDir, "working-dir", ".", "base working directory for the run")
	cmd.Flags().StringVar(&opts.project, "project", "", "project name to resolve the workflow within")
	cmd.Flags().StringVar(&opts.codexPath, "codex-path", "", "path to codex binary")
	cmd.Flags().StringVar(&opts.claudePath, "claude-path", "", "path to claude binary")
	cmd.Flags().StringVar(&opts.piPath, "pi-path", "", "path to pi binary")
	cmd.Flags().StringVar(&opts.opencodePath, "opencode-path", "", "path to opencode binary")
	cmd.Flags().StringVar(&opts.fakeProviderPath, "fake-provider-path", "", "path to fake provider responses JSON")
	cmd.Flags().StringVar(&opts.logFormat, "log-format", "text", "text or json")
	cmd.Flags().StringVar(&opts.eventsJSONL, "events-jsonl", "", "events JSONL path")
	cmd.Flags().BoolVar(&opts.noColor, "no-color", false, "disable color output")
}

func addInteractiveFlags(cmd *cobra.Command, opts *options) {
	cmd.Flags().BoolP("it", "i", false, "run locally in the foreground")
	cmd.Flags().BoolP("tty", "t", false, "run locally in the foreground")
	_ = cmd.Flags().MarkHidden("tty")
	cmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		it, _ := cmd.Flags().GetBool("it")
		tty, _ := cmd.Flags().GetBool("tty")
		opts.interactive = it || tty
		return nil
	}
}

func buildUseCase(opts *options) (*runworkflow.RunWorkflowUseCase, error) {
	return bootstrap.NewRunWorkflowUseCase(bootstrap.RuntimeOptions{
		CodexPath:        opts.codexPath,
		ClaudePath:       opts.claudePath,
		PiPath:           opts.piPath,
		OpencodePath:     opts.opencodePath,
		FakeProviderPath: opts.fakeProviderPath,
		LogFormat:        opts.logFormat,
		EventsJSONL:      opts.eventsJSONL,
		// EventWriter is intentionally nil: the stdout
		// event sink is a line-oriented printer that
		// would otherwise interleave raw event lines
		// into the TUI's bubbletea pane (causing the
		// rendering breakage the user reported). The
		// events.jsonl file is still written; users
		// can `tail` it manually when they need a
		// live feed. CLI subcommands that want
		// streaming output (e.g. the non-TUI `run`
		// path) can opt back in by passing an
		// explicit writer via a new option.
		EventWriter: nil,
		// DisableStdoutSink is belt-and-suspenders:
		// even if a future caller accidentally sets
		// EventWriter, the runtime won't instantiate
		// the stdout sink. The goal TUI is the only
		// consumer that hits this buildUseCase via
		// the bubbletea path, so it's safe to kill
		// the sink unconditionally here.
		DisableStdoutSink: true,
	})
}

func daemonProviderEnv(base []string, opts *options) ([]string, error) {
	env := append([]string{}, base...)
	if path, err := paths.ResolveAbsolute(opts.codexPath); err != nil {
		return nil, err
	} else if path != "" {
		env = append(env, "AGENTFLOW_CODEX_PATH="+path)
	}
	if path, err := paths.ResolveAbsolute(opts.claudePath); err != nil {
		return nil, err
	} else if path != "" {
		env = append(env, "AGENTFLOW_CLAUDE_PATH="+path)
	}
	if path, err := paths.ResolveAbsolute(opts.piPath); err != nil {
		return nil, err
	} else if path != "" {
		env = append(env, "AGENTFLOW_PI_PATH="+path)
	}
	if path, err := paths.ResolveAbsolute(opts.opencodePath); err != nil {
		return nil, err
	} else if path != "" {
		env = append(env, "AGENTFLOW_OPENCODE_PATH="+path)
	}
	if path, err := paths.ResolveAbsolute(opts.fakeProviderPath); err != nil {
		return nil, err
	} else if path != "" {
		env = append(env, "AGENTFLOW_FAKE_PROVIDER_PATH="+path)
	}
	return env, nil
}
