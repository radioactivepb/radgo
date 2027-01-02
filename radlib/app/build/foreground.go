package build

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"sync/atomic"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/term"
)

// DefaultForegroundGrace is how long a program run in the foreground
// has to end after the build is interrupted or fails, before it is
// killed.
//
// Experimental: new in 1.4.
const DefaultForegroundGrace = 10 * time.Second

// Foreground runs name with args in the project root as if it had been
// started from the shell, and waits for it: for a program whose output
// is the point, such as the one just built. It gets the terminal
// itself: it reads the build's standard input and writes straight to
// its standard output and error, so colors, prompts and progress lines
// work. Meanwhile app/build draws no status lines and holds what other
// steps print until the program has ended. Only one program runs in the
// foreground at a time; another call waits.
//
// Ctrl+C in a terminal reaches the program as it reaches the build.
// When ctx is cancelled for another reason, such as a failed step, the
// program is sent an interrupt first (Windows cannot send one to
// another program, so there it is only given the time). It is killed if
// it still runs [DefaultForegroundGrace] later.
//
// The error says which command failed and wraps the *exec.ExitError.
// [Builder.Main] ends with the program's own exit code if that error is
// what made the build fail. go run does not pass a code on: "go run
// build.go" then prints "exit status N" and ends with 1.
//
// Experimental: new in 1.4.
func (r *Run) Foreground(ctx context.Context, name string, args ...string) error {
	return r.foreground(ctx, r.Command(ctx, name, args...), DefaultForegroundGrace)
}

// ForegroundOptions configure [Builder.Foreground]. The zero value runs
// the program without arguments in the project root.
//
// Experimental: new in 1.4.
type ForegroundOptions struct {
	// Args are the program's arguments.
	Args []string
	// Env adds environment variables ("NAME=value") to the build's own.
	Env []string
	// Dir is the folder the program starts in, relative to the project
	// root. Empty means the project root.
	Dir string
	// Grace is how long the program has to end after an interrupt
	// before it is killed. Zero means DefaultForegroundGrace.
	Grace time.Duration
}

// Foreground adds a step that runs the program of the Exe step exe, as
// built for this machine, in the foreground as [Run.Foreground] does,
// for steps such as "run" and "demo":
//
//	b.Foreground("run", app, nil)
//	b.Foreground("demo", app, &build.ForegroundOptions{Args: []string{"--demo"}})
//
// The step depends on exe and always runs. It fails when it is to run
// if exe does not build for this machine. It panics if exe is not an
// Exe step, and like [Builder.Step].
//
// Experimental: new in 1.4.
func (b *Builder) Foreground(name string, exe *Step, opt *ForegroundOptions) *Step {
	o := ForegroundOptions{}
	if opt != nil {
		o = *opt
		o.Args, o.Env = slices.Clone(o.Args), slices.Clone(o.Env)
	}
	if o.Grace <= 0 {
		o.Grace = DefaultForegroundGrace
	}
	mustExe(exe, "Foreground")
	bin := exe.Binary(Host())
	s := b.newStep(name, func(ctx context.Context, r *Run) error {
		cmd := r.Command(ctx, bin, o.Args...)
		cmd.Dir = r.Path(o.Dir)
		if len(o.Env) > 0 {
			// With an environment of its own, exec does not set PWD.
			cmd.Env = append(append(os.Environ(), "PWD="+cmd.Dir), o.Env...)
		}
		return r.foreground(ctx, cmd, o.Grace)
	})
	if bin == "" {
		s.invalid = fmt.Errorf("%s is not built for %s", exe.name, Host())
	}
	return s.DependOn(exe)
}

// exitError is the failure of a program run in the foreground, whose
// exit code becomes that of the build.
type exitError struct {
	err  error
	code int
}

func (e *exitError) Error() string { return e.err.Error() }
func (e *exitError) Unwrap() error { return e.err }

// foreground runs cmd, which was made by r.Command with ctx, with the
// terminal.
func (r *Run) foreground(ctx context.Context, cmd *exec.Cmd, grace time.Duration) error {
	b := r.b
	select {
	case b.fg <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-b.fg }()

	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt)
	defer signal.Stop(sigs)
	var interrupted atomic.Bool
	gotInterrupt := func(wait time.Duration) bool {
		select {
		case <-sigs:
			interrupted.Store(true)
		case <-time.After(wait):
		}
		return interrupted.Load()
	}
	onTerminal := isTerminalReader(os.Stdin) || isTerminalWriter(b.stdout) || isTerminalWriter(b.stderr)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, b.stdout, b.stderr
	cmd.WaitDelay = grace
	cmd.Cancel = func() error {
		// Ctrl+C in a terminal goes to the program too; a second
		// interrupt would make many programs quit without saving. The
		// signal may arrive here a moment after ctx is cancelled.
		if onTerminal && gotInterrupt(200*time.Millisecond) {
			return os.ErrProcessDone // nothing to add to its result
		}
		if err := cmd.Process.Signal(os.Interrupt); errors.Is(err, os.ErrProcessDone) {
			return err
		}
		return nil // WaitDelay ends a program that goes on
	}
	if b.verbose {
		r.Logf("$ %s", cmd.Args)
	}
	b.hold()
	defer b.release()
	err := cmd.Run()
	if gotInterrupt(0) && err == nil {
		b.fgInterrupted.Store(true)
	}
	if err != nil {
		err = fmt.Errorf("%s: %w", cmd.Args[0], err)
		var x *exec.ExitError
		if errors.As(err, &x) && x.ExitCode() > 0 {
			return &exitError{err: err, code: x.ExitCode()}
		}
	}
	return err
}

func isTerminalReader(f *os.File) bool { return f != nil && term.IsTerminal(f) }

func isTerminalWriter(w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && term.IsTerminal(f)
}

// heldText is output that waits for a program in the foreground to end.
type heldText struct {
	w io.Writer
	p []byte
}

// write writes p to w, or holds it while a program has the terminal. The
// caller holds b.outMu.
func (b *Builder) write(w io.Writer, p []byte) {
	if len(p) == 0 {
		return
	}
	if !b.holding {
		w.Write(p)
		return
	}
	if len(p) > maxLog {
		p = p[len(p)-maxLog:]
		b.heldDropped = true
	}
	b.held = append(b.held, heldText{w, slices.Clone(p)})
	b.heldSize += len(p)
	for b.heldSize > maxLog {
		b.heldSize -= len(b.held[0].p)
		b.held = b.held[1:]
		b.heldDropped = true
	}
}

// hold takes the live status lines off the screen and keeps back what is
// written from now on.
func (b *Builder) hold() {
	b.outMu.Lock()
	defer b.outMu.Unlock()
	if u := b.ui; u != nil && u.drawn > 0 {
		fmt.Fprintf(b.stderr, "\x1b[%dA\x1b[J", u.drawn)
		u.drawn = 0
	}
	b.holding = true
}

// release writes what was held.
func (b *Builder) release() {
	b.outMu.Lock()
	b.holding = false
	if b.heldDropped {
		io.WriteString(b.stderr, "[earlier output dropped]\n")
	}
	for _, h := range b.held {
		h.w.Write(h.p)
	}
	b.held, b.heldSize, b.heldDropped = nil, 0, false
	u := b.ui
	b.outMu.Unlock()
	if u != nil && u.live {
		u.print("")
	}
}
