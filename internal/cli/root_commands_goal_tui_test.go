package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
)

// TestUseTUISelectsTUIOnTTYs asserts that useTUI returns true
// when both stdin and stdout are TTYs and neither flag is set.
// We fake the TTY by pointing InOrStdin/OutOrStdout at
// /dev/tty (which exists on macOS/Linux dev boxes); the test
// is skipped if /dev/tty is not available.
func TestUseTUISelectsTUIOnTTYs(t *testing.T) {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("/dev/tty not available: %v", err)
	}
	defer tty.Close()

	cmd := &cobra.Command{}
	cmd.SetIn(tty)
	cmd.SetOut(tty)
	opts := &options{}
	if !useTUI(cmd, opts) {
		t.Fatal("useTUI should return true when both streams are TTY")
	}
}

// TestUseTUIRejectsPipeStdin asserts that useTUI returns false
// when stdin is a pipe (a non-TTY file).
func TestUseTUIRejectsPipeStdin(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	defer r.Close()
	defer w.Close()

	cmd := &cobra.Command{}
	cmd.SetIn(r)
	cmd.SetOut(os.Stdout)
	opts := &options{}
	if useTUI(cmd, opts) {
		t.Fatal("useTUI should return false when stdin is a pipe")
	}
}

// TestUseTUIRejectsPipeStdout asserts that useTUI returns false
// when stdout is a pipe.
func TestUseTUIRejectsPipeStdout(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	defer r.Close()
	defer w.Close()

	cmd := &cobra.Command{}
	cmd.SetIn(os.Stdin)
	cmd.SetOut(w)
	opts := &options{}
	if useTUI(cmd, opts) {
		t.Fatal("useTUI should return false when stdout is a pipe")
	}
}

// TestUseTUIRejectsYesFlag asserts that --yes always skips the
// TUI, even on a TTY. This preserves the documented
// "single round-trip" semantics.
func TestUseTUIRejectsYesFlag(t *testing.T) {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("/dev/tty not available: %v", err)
	}
	defer tty.Close()

	cmd := &cobra.Command{}
	cmd.SetIn(tty)
	cmd.SetOut(tty)
	opts := &options{goalYes: true}
	if useTUI(cmd, opts) {
		t.Fatal("useTUI should return false when --yes is set")
	}
}

// TestUseTUIRejectsNonInteractiveFlag mirrors the previous test
// for --non-interactive.
func TestUseTUIRejectsNonInteractiveFlag(t *testing.T) {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("/dev/tty not available: %v", err)
	}
	defer tty.Close()

	cmd := &cobra.Command{}
	cmd.SetIn(tty)
	cmd.SetOut(tty)
	opts := &options{goalNonInteractive: true}
	if useTUI(cmd, opts) {
		t.Fatal("useTUI should return false when --non-interactive is set")
	}
}

// Sanity: keep filepath import alive (used in other tests).
var _ = filepath.Join
