//go:build linux || darwin

package ttyin

import (
	"context"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"
)

// Reader reads from a terminal. Read and Close may be called from
// different goroutines; Read must not be called concurrently with itself.
type Reader struct {
	f      *os.File
	fd     int
	pr, pw int // wake-up pipe
	closed atomic.Bool
	mu     sync.RWMutex // Read holds it shared; Close takes it to free the pipe
}

// New returns a Reader for f, which should be a terminal.
func New(f *os.File) (*Reader, error) {
	fd := int(f.Fd())
	var p [2]int
	if err := syscall.Pipe(p[:]); err != nil {
		return nil, err
	}
	if fd >= 1024 || p[0] >= 1024 || p[1] >= 1024 { // FD_SETSIZE
		syscall.Close(p[0])
		syscall.Close(p[1])
		return nil, ErrUnsupported
	}
	syscall.CloseOnExec(p[0])
	syscall.CloseOnExec(p[1])
	syscall.SetNonblock(p[0], true)
	syscall.SetNonblock(p[1], true)
	return &Reader{f: f, fd: fd, pr: p[0], pw: p[1]}, nil
}

// wake is run by context.AfterFunc, possibly after Read returned: it
// writes only while the pipe is open.
func (r *Reader) wake() {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if !r.closed.Load() {
		syscall.Write(r.pw, []byte{0})
	}
}

func fdSet(s *syscall.FdSet, fd int) {
	bits := int(unsafe.Sizeof(s.Bits[0])) * 8
	s.Bits[fd/bits] |= 1 << (uint(fd) % uint(bits))
}

func fdIsSet(s *syscall.FdSet, fd int) bool {
	bits := int(unsafe.Sizeof(s.Bits[0])) * 8
	return s.Bits[fd/bits]&(1<<(uint(fd)%uint(bits))) != 0
}

// Read reads into p once input is available. It returns ctx.Err() when
// ctx ends first and ErrClosed after Close; no input is lost either way.
func (r *Reader) Read(ctx context.Context, p []byte) (int, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for {
		if r.closed.Load() {
			return 0, ErrClosed
		}
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		stop := context.AfterFunc(ctx, r.wake)
		var set syscall.FdSet
		fdSet(&set, r.fd)
		fdSet(&set, r.pr)
		err := doSelect(max(r.fd, r.pr)+1, &set)
		stop()
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return 0, err
		}
		if fdIsSet(&set, r.pr) {
			var b [64]byte
			for {
				if n, _ := syscall.Read(r.pr, b[:]); n <= 0 {
					break
				}
			}
			continue // the loop checks closed and ctx
		}
		if fdIsSet(&set, r.fd) {
			for {
				n, err := syscall.Read(r.fd, p)
				if err == syscall.EINTR {
					continue
				}
				if n < 0 {
					n = 0
				}
				if n == 0 && err == nil && len(p) > 0 {
					err = io.EOF // hung up
				}
				return n, err
			}
		}
	}
}

// Close ends a running Read with ErrClosed and frees the wake-up pipe. It
// does not close the terminal.
func (r *Reader) Close() error {
	if r.closed.Swap(true) {
		return nil
	}
	syscall.Write(r.pw, []byte{0})
	r.mu.Lock()
	defer r.mu.Unlock()
	syscall.Close(r.pr)
	syscall.Close(r.pw)
	return nil
}

// Discard drops input that the terminal has received and Read has not
// returned. Do not call it while a Read runs.
func (r *Reader) Discard() {
	if r.closed.Load() {
		return
	}
	flushInput(r.fd)
}
