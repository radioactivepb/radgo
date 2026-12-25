package proc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// StartDetached starts cmd so that it outlives this program, and watches
// it for up to wait: the way to start another application and still tell
// the user when it failed at once.
//
// If the program ends within wait with a failure (a status other than 0,
// or on Unix a signal), the error wraps an *exec.ExitError. If it ends
// with status 0 (as a program does that hands its work to a running copy
// of itself), or is still running after wait, the result is nil. A wait
// of zero or less does not watch at all. If ctx ends first, the error
// wraps ctx.Err() and the program is left running.
//
// The program gets a session of its own on Linux and macOS
// (SysProcAttr.Setsid, with Setpgid cleared), so closing the terminal or
// ending this program's process group does not reach it. On Windows it
// gets its own process group and no console window (SysProcAttr may ask
// for CREATE_NEW_CONSOLE or DETACHED_PROCESS instead), and it leaves this
// program's job object if the job allows that. What a session or a group
// does not cover still ends it: a Windows job that forbids leaving (such
// as a Group of Start), a systemd unit that stops all its processes, or
// EndTree on this program while it runs.
//
// cmd must be made with exec.Command, not exec.CommandContext, and its
// Stdin, Stdout and Stderr must be nil (the null device) or an *os.File:
// a pipe would tie the program to this one. Point Stderr at a file to
// keep what it says about a failure. cmd.Process names the started
// program; StartDetached collects its exit status itself, so do not call
// cmd.Wait, and read cmd.ProcessState only after an *exec.ExitError.
//
// Experimental: new in 0.6.
func StartDetached(ctx context.Context, cmd *exec.Cmd, wait time.Duration) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("proc: start: %w", err)
	}
	if cmd.Cancel != nil {
		return errors.New("proc: start detached: the command has a context, which would kill it")
	}
	for _, s := range []any{cmd.Stdin, cmd.Stdout, cmd.Stderr} {
		if _, ok := s.(*os.File); s != nil && !ok {
			return errors.New("proc: start detached: stdin, stdout and stderr must be files or nil")
		}
	}
	name := filepath.Base(cmd.Path)
	if err := detach(cmd); err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("proc: start %s: %w", name, err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }() // collects it, however long it runs
	if wait <= 0 {
		return nil
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	var err error
	select {
	case err = <-done:
	case <-ctx.Done():
		return fmt.Errorf("proc: %s: %w", name, ctx.Err())
	case <-timer.C:
		select {
		case err = <-done: // it ended just in time
		default:
		}
	}
	if err != nil {
		return fmt.Errorf("proc: %s: %w", name, err)
	}
	return nil
}
