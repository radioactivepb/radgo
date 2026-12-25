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

// tryWrite writes as much of b as the pipe has room for, without waiting,
// and returns how much that was.
func tryWrite(w *os.File, b []byte) int {
	c, err := w.SyscallConn()
	if err != nil {
		return 0
	}
	n := 0
	_ = c.Write(func(fd uintptr) bool {
		n, err = syscall.Write(int(fd), b)
		return true
	})
	return max(n, 0) // write finds out about errors
}

// inherit gives the process its ends of the pipes.
func inherit(c *exec.Cmd, in, out *os.File) string {
	c.ExtraFiles = []*os.File{in, out}
	return "3,4"
}

func inherited(s string) (in, out *os.File, err error) {
	if s != "3,4" {
		return nil, nil, errors.New("no pipes")
	}
	for fd := 3; fd <= 4; fd++ {
		syscall.CloseOnExec(fd)
		// Then os.File lets the runtime wait. A thread that waits in a read
		// itself has the runtime look after it all the time.
		if err := syscall.SetNonblock(fd, true); err != nil {
			return nil, nil, err
		}
	}
	return os.NewFile(3, "orders"), os.NewFile(4, "answers"), nil
}

// leaveAlone keeps signals that are for the app from ending the helper: a
// terminal sends them to both.
func leaveAlone() { signal.Ignore(syscall.SIGINT, syscall.SIGQUIT, syscall.SIGHUP) }
