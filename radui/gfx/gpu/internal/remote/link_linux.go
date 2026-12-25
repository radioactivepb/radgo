package remote

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/memfd"
)

// Linux has a helper of its own (package chelper), so this is here for the
// tests, which are quicker to run on it than on the other systems.

func unavailable() error { return nil }

// handle is a file descriptor.
type handle int

// link hands things to the helper: it opens those of the app itself.
type link struct{}

func prepare(*exec.Cmd) (*link, error)           { return &link{}, nil }
func (l *link) connect(int, time.Duration) error { return nil }
func accept() (*link, error)                     { return &link{}, nil }
func (l *link) pass(h handle) (uint64, error)    { return uint64(h), nil }
func (l *link) close()                           {}
func (l *link) take(token uint64) (handle, error) {
	fd, err := syscall.Open(fmt.Sprintf("/proc/%d/fd/%d", os.Getppid(), token), syscall.O_RDWR|syscall.O_CLOEXEC, 0)
	return handle(fd), err
}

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

// memory is shared by the app and the helper.
type memory struct{ f *memfd.File }

func newMemory(n int) (*memory, error) {
	f, err := memfd.Create("radgo-gpu", n)
	if err != nil {
		return nil, err
	}
	return &memory{f}, nil
}

func openMemory(h handle, n int) (*memory, error) {
	b, err := syscall.Mmap(int(h), 0, n, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		syscall.Close(int(h))
		return nil, err
	}
	return &memory{&memfd.File{FD: int(h), Data: b}}, nil
}

func (m *memory) bytes() []byte  { return m.f.Data }
func (m *memory) handle() handle { return handle(m.f.FD) }

func (m *memory) close() { _ = m.f.Close() }
