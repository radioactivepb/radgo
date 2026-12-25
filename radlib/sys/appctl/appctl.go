package appctl

import (
	"context"
	"errors"
	"fmt"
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

// AskQuit asks the process pid to quit, as its own Quit command would. It
// never forces, and does not wait for the process to end (use
// proc.WaitExit).
//
// It returns an error matching proc.ErrNotFound when there is no such
// process, ErrNoApp when the process has nothing to ask, ErrRefused when
// it says no (where the system lets that be seen), errors.ErrUnsupported
// on Linux and the BSDs, fs.ErrPermission for a program on Windows with
// more rights, and the context's error when it ends before the program has
// answered.
func AskQuit(ctx context.Context, pid int) error {
	return run(ctx, pid, askQuit)
}

// BringToFront asks the system to show the windows of the process pid in
// front of the others.
//
// It returns an error matching proc.ErrNotFound when there is no such
// process, ErrNoApp when the process has no window or application,
// ErrRefused when macOS declines (since macOS 14 activation is only a
// request), errors.ErrUnsupported on Windows and on a Linux desktop
// without KWin, and the context's error when it ends first. On Linux it
// takes 1.5 seconds.
func BringToFront(ctx context.Context, pid int) error {
	return run(ctx, pid, bringToFront)
}

func run(ctx context.Context, pid int, f func(context.Context, int) error) error {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, DefaultTimeout)
		defer cancel()
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("appctl: %w", err)
	}
	p, err := proc.Find(pid)
	if err == nil && p.Zombie {
		err = proc.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("appctl: process %d: %w", pid, err)
	}
	return f(ctx, pid)
}
