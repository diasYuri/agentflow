package cli

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/diasYuri/agentflow/internal/tui/app"
	"github.com/diasYuri/agentflow/internal/tui/theme"
)

func newTUICommand() *cobra.Command {
	var opts app.Options
	var noMouse bool
	cmd := &cobra.Command{
		Use:   "tui",
		Short: "Launch the interactive TUI",
		RunE: func(cmd *cobra.Command, args []string) error {
			settings := app.LoadTUISettings()
			opts = app.ResolveStartupOptions(opts, settings, noMouse)
			p := app.NewProgram(opts)
			_, err := p.Run()
			return err
		},
	}
	cmd.Flags().StringVar(&opts.Workflow, "workflow", "", "initial workflow to select")
	cmd.Flags().StringVar(&opts.Run, "run", "", "initial run to select")
	cmd.Flags().BoolVar(&opts.Daemon, "daemon", false, "require daemon connection")
	cmd.Flags().BoolVar(&noMouse, "no-mouse", false, "disable mouse support")
	cmd.Flags().Var(&themeValue{mode: &opts.Theme}, "theme", "theme mode (auto, light, dark)")
	return cmd
}

type themeValue struct {
	mode *theme.Mode
}

func (v *themeValue) String() string { return string(*v.mode) }
func (v *themeValue) Set(s string) error {
	switch s {
	case "auto", "light", "dark":
		*v.mode = theme.Mode(s)
		return nil
	default:
		return fmt.Errorf("invalid theme %q", s)
	}
}
func (v *themeValue) Type() string { return "string" }

func Execute(ctx context.Context) error {
	cmd := NewRootCommand()
	cmd.SetContext(ctx)
	return cmd.Execute()
}
