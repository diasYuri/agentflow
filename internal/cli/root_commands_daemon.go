package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/diasYuri/agentflow/internal/daemon"
	"github.com/diasYuri/agentflow/internal/workflowctl/paths"
)

func newDaemonCommand(opts *options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "daemon",
		Short: "Control agentflowd",
	}
	cmd.AddCommand(newDaemonStartCommand(opts), newDaemonStopCommand(), newDaemonStatusCommand())
	return cmd
}

func newDaemonStartCommand(opts *options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "start",
		Short: "Start agentflowd in the background",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client := newDaemonClient("")
			if status, err := client.Status(cmd.Context()); err == nil && status.Running {
				f := newCLIFormat(isInteractiveWriter(cmd.OutOrStdout()))
				fmt.Fprintln(cmd.OutOrStdout(), f.block(
					f.title("agentflowd already running"),
					f.keyValueLines([][2]string{
						{"pid", fmt.Sprint(status.PID)},
						{"socket", status.Socket},
					}),
				))
				return nil
			}
			path, err := paths.FindBinary("agentflowd", "AGENTFLOWD_PATH")
			if err != nil {
				return err
			}
			cfg := daemon.DefaultConfig()
			if err := os.MkdirAll(filepath.Dir(cfg.LogPath), 0o755); err != nil {
				return err
			}
			logFile, err := os.OpenFile(cfg.LogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
			if err != nil {
				return err
			}
			proc := exec.Command(path)
			proc.Stdout = logFile
			proc.Stderr = logFile
			env, err := daemonProviderEnv(os.Environ(), opts)
			if err != nil {
				_ = logFile.Close()
				return err
			}
			proc.Env = env
			if err := proc.Start(); err != nil {
				_ = logFile.Close()
				return err
			}
			_ = logFile.Close()
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				status, err := client.Status(cmd.Context())
				if err == nil && status.Running {
					f := newCLIFormat(isInteractiveWriter(cmd.OutOrStdout()))
					fmt.Fprintln(cmd.OutOrStdout(), f.block(
						f.title("agentflowd started"),
						f.keyValueLines([][2]string{
							{"pid", fmt.Sprint(status.PID)},
							{"socket", status.Socket},
						}),
					))
					return nil
				}
				time.Sleep(100 * time.Millisecond)
			}
			f := newCLIFormat(isInteractiveWriter(cmd.OutOrStdout()))
			fmt.Fprintln(cmd.OutOrStdout(), f.block(
				f.title("agentflowd starting"),
				f.keyValueLines([][2]string{
					{"pid", fmt.Sprint(proc.Process.Pid)},
					{"socket", cfg.SocketPath},
				}),
			))
			return nil
		},
	}
	cmd.Flags().StringVar(&opts.codexPath, "codex-path", "", "path to codex binary for daemon workflow runs")
	cmd.Flags().StringVar(&opts.claudePath, "claude-path", "", "path to claude binary for daemon workflow runs")
	cmd.Flags().StringVar(&opts.piPath, "pi-path", "", "path to pi binary for daemon workflow runs")
	cmd.Flags().StringVar(&opts.opencodePath, "opencode-path", "", "path to opencode binary for daemon workflow runs")
	cmd.Flags().StringVar(&opts.fakeProviderPath, "fake-provider-path", "", "path to fake provider responses JSON for daemon workflow runs")
	return cmd
}

func newDaemonStopCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "stop",
		Short: "Stop agentflowd",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if _, err := newDaemonClient("").Stop(cmd.Context()); err != nil {
				return err
			}
			f := newCLIFormat(isInteractiveWriter(cmd.OutOrStdout()))
			fmt.Fprintln(cmd.OutOrStdout(), f.note("agentflowd stopping"))
			return nil
		},
	}
}

func newDaemonStatusCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show agentflowd status",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			status, err := newDaemonClient("").Status(cmd.Context())
			if err != nil {
				return err
			}
			f := newCLIFormat(isInteractiveWriter(cmd.OutOrStdout()))
			fmt.Fprintln(cmd.OutOrStdout(), f.block(
				f.title("agentflowd status"),
				f.keyValueLines([][2]string{
					{"running", fmt.Sprint(status.Running)},
					{"pid", fmt.Sprint(status.PID)},
					{"socket", status.Socket},
					{"runs", fmt.Sprint(status.Runs)},
				}),
			))
			return nil
		},
	}
}
