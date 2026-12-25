package appctl

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/proc"
)

var (
	// ErrNoApp: the process runs, but has no application or window to ask
	// or show.
	ErrNoApp = errors.New("appctl: the process has no application or window")
	// ErrRefused: the program, or the system, said no.
	ErrRefused = errors.New("appctl: the request was refused")
)

// DefaultTimeout bounds a call whose context has no deadline.
const DefaultTimeout = 10 * time.Second

// AskQuit asks the process p, as proc.List or proc.Find saw it, to quit,
// as its own Quit command would. It never forces, and does not wait for
// the process to end (use proc.WaitExit).
//
// It returns an error matching proc.ErrNotFound when p has ended, or its
// PID now belongs to a process with another start time, fs.ErrInvalid
// when p has a zero Start and so cannot be told from another process,
// ErrNoApp when the process has nothing to ask, ErrRefused when
// it says no (where the system lets that be seen), errors.ErrUnsupported
// on Linux and the BSDs, fs.ErrPermission for a program on Windows with
// more rights, and the context's error when it ends before the program has
// answered.
func AskQuit(ctx context.Context, p proc.Process) error {
	return run(ctx, p, askQuit)
}

// BringToFront asks the system to show the windows of the process p, as
// proc.List or proc.Find saw it, in front of the others.
//
// It returns an error matching proc.ErrNotFound when p has ended or its
// PID belongs to another process, and fs.ErrInvalid when p has a zero
// Start, as AskQuit does; ErrNoApp when the process has no window or application,
// ErrRefused when macOS declines (since macOS 14 activation is only a
// request), errors.ErrUnsupported on Windows and on a Linux desktop
// without KWin, and the context's error when it ends first. On Linux it
// takes 1.5 seconds.
func BringToFront(ctx context.Context, p proc.Process) error {
	return run(ctx, p, bringToFront)
}

func run(ctx context.Context, p proc.Process, f func(context.Context, int) error) error {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, DefaultTimeout)
		defer cancel()
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("appctl: %w", err)
	}
	if p.PID > 0 && p.Start.IsZero() {
		return fmt.Errorf("appctl: process %d: start time unknown: %w", p.PID, fs.ErrInvalid)
	}
	// The system calls below take the PID alone, so a small window remains
	// in which it can pass to another process.
	now, err := proc.Find(p.PID)
	// A system that will not say when a process started does not make it
	// another one.
	if err == nil && (now.Zombie || !now.Start.IsZero() && !now.Start.Equal(p.Start)) {
		err = proc.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("appctl: process %d: %w", p.PID, err)
	}
	return f(ctx, p.PID)
}
