//go:build linux || (darwin && arm64)

package remote

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
)

func exit(code int) { os.Exit(code) }

func newPipe() (r, w *os.File, err error) { return os.Pipe() }

// inherit gives the process its ends of the pipes.
func inherit(c *exec.Cmd, in, out *os.File) string {
	c.ExtraFiles = []*os.File{in, out}
	return "3,4"
}

func inherited(s string) (in, out *os.File, err error) {
	if s != "3,4" {
		return nil, nil, errors.New("no pipes")
	}
	syscall.CloseOnExec(3)
	syscall.CloseOnExec(4)
	return os.NewFile(3, "orders"), os.NewFile(4, "answers"), nil
}

// leaveAlone keeps signals that are for the app from ending the helper: a
// terminal sends them to both.
func leaveAlone() { signal.Ignore(syscall.SIGINT, syscall.SIGQUIT, syscall.SIGHUP) }
