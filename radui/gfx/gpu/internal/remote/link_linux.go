package remote

import (
	"fmt"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/memfd"
)

// Linux has a helper of its own (package chelper), so this is here for the
// tests, which are quicker to run on it than on the other systems.

func program() (string, bool, error) { return ownProgram() }

// handle is a file descriptor.
type handle int

// link hands things to the helper: it opens those of the app itself. So the
// app has them twice until the helper ends, or a frame that is dropped could
// take its memory away too early.
type link struct {
	mu   sync.Mutex
	kept []int
}

func prepare(*exec.Cmd) (*link, error)           { return &link{}, nil }
func (l *link) start(c *exec.Cmd) error          { return c.Start() }
func (l *link) connect(int, time.Duration) error { return nil }
func accept() (*link, error)                     { return &link{}, nil }
func (l *link) pass(h handle) (uint64, error) {
	fd, err := syscall.Dup(int(h))
	if err != nil {
		return 0, err
	}
	syscall.CloseOnExec(fd)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.kept = append(l.kept, fd)
	return uint64(fd), nil
}
func (l *link) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, fd := range l.kept {
		_ = syscall.Close(fd)
	}
	l.kept = nil
}
func (l *link) take(token uint64) (handle, error) {
	fd, err := syscall.Open(fmt.Sprintf("/proc/%d/fd/%d", os.Getppid(), token), syscall.O_RDWR|syscall.O_CLOEXEC, 0)
	return handle(fd), err
}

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
