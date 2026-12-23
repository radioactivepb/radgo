package lsp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/proc"
)

// Start runs cmd as a language server and returns a ready Client: it
// starts cmd in a process group of its own (sys/proc), so that stopping
// the server also ends what it started, talks to it over its standard
// input and output, keeps the last Options.MaxStderrBytes of its standard
// error (Client.Stderr), and runs initialize. On Windows it sets
// CREATE_NO_WINDOW unless cmd.SysProcAttr already has creation flags, so
// a GUI program shows no console window.
//
// cmd must not have been started, and its Stdin, Stdout and Stderr must
// be nil: Start sets them. ctx bounds the start and initialize only.
// Where sys/proc has no process groups, only the server process itself is
// stopped.
func Start(ctx context.Context, cmd *exec.Cmd, opt *Options) (*Client, error) {
	if cmd.Process != nil {
		return nil, errors.New("lsp: start: command already started")
	}
	if cmd.Stdin != nil || cmd.Stdout != nil || cmd.Stderr != nil {
		return nil, errors.New("lsp: start: Stdin, Stdout and Stderr must be nil")
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("lsp: start: %w", err)
	}
	max := DefaultMaxStderrBytes
	if opt != nil && opt.MaxStderrBytes > 0 {
		max = opt.MaxStderrBytes
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("lsp: start: %w", err)
	}
	// Not StdoutPipe: Wait would close it when the server exits, maybe
	// before its last messages are read.
	stdout, stdoutW, err := os.Pipe()
	if err != nil {
		stdin.Close()
		return nil, fmt.Errorf("lsp: start: %w", err)
	}
	cmd.Stdout = stdoutW
	t := newTail(max)
	cmd.Stderr = t
	if cmd.WaitDelay == 0 {
		// A child that keeps standard error open must not hold up Wait.
		cmd.WaitDelay = time.Second
	}
	hideWindow(cmd)
	var p process
	g, err := proc.Start(cmd)
	if err != nil && errors.Is(err, proc.ErrUnsupported) && cmd.Process == nil {
		err = cmd.Start()
		if err == nil {
			p = newCmdProc(cmd)
		}
	} else if err == nil {
		p = &groupProc{g: g}
	}
	stdoutW.Close() // the server holds its own copy
	if err != nil {
		stdin.Close()
		stdout.Close()
		return nil, fmt.Errorf("lsp: start: %w", err)
	}
	c := newClient(stdio{stdout, stdin}, opt, p, t)
	if err := c.initialize(ctx); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

// stdio joins a server's standard output and input into one stream.
type stdio struct {
	io.ReadCloser
	w io.WriteCloser
}

func (s stdio) Write(p []byte) (int, error) { return s.w.Write(p) }

func (s stdio) Close() error {
	err := s.w.Close()
	if e := s.ReadCloser.Close(); err == nil {
		err = e
	}
	return err
}

// process is a running server process.
type process interface {
	done() <-chan struct{}
	// exitCode is valid once done is closed.
	exitCode() int
	// stop ends the process and everything it started, by force, and
	// waits for that until ctx ends.
	stop(ctx context.Context)
}

type groupProc struct{ g *proc.Group }

func (p *groupProc) done() <-chan struct{} { return p.g.Done() }
func (p *groupProc) exitCode() int         { return exitCode(p.g.Wait(context.Background())) }
func (p *groupProc) stop(ctx context.Context) {
	p.g.Stop(ctx, 0)
	p.g.Wait(ctx)
	p.g.Close()
}

type cmdProc struct {
	cmd  *exec.Cmd
	ch   chan struct{}
	werr error
}

func newCmdProc(cmd *exec.Cmd) *cmdProc {
	p := &cmdProc{cmd: cmd, ch: make(chan struct{})}
	go func() {
		p.werr = cmd.Wait()
		close(p.ch)
	}()
	return p
}

func (p *cmdProc) done() <-chan struct{} { return p.ch }
func (p *cmdProc) exitCode() int         { return exitCode(p.werr) }
func (p *cmdProc) stop(ctx context.Context) {
	p.cmd.Process.Kill()
	select {
	case <-p.ch:
	case <-ctx.Done():
	}
}

// exitCode returns the exit code in a Wait error: 0 for nil, -1 when it
// is not known (a signal).
func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -1
}
