//go:build unix

package dbus

import (
	"net"
	"os"
	"sync"
	"syscall"
)

// fdQueue holds received descriptors in arrival order; messages take
// theirs in the order they are read, which is the order they were sent.
type fdQueue struct {
	mu  sync.Mutex
	fds []int
}

func (q *fdQueue) push(fds []int) {
	q.mu.Lock()
	q.fds = append(q.fds, fds...)
	q.mu.Unlock()
}

func (q *fdQueue) take(n int) []*os.File {
	q.mu.Lock()
	defer q.mu.Unlock()
	n = min(n, len(q.fds))
	out := make([]*os.File, n)
	for i := range out {
		out[i] = os.NewFile(uintptr(q.fds[i]), "dbus-fd")
	}
	q.fds = q.fds[n:]
	return out
}

func (q *fdQueue) closeAll() {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, fd := range q.fds {
		syscall.Close(fd)
	}
	q.fds = nil
}

// fdReader reads a Unix socket, collecting SCM_RIGHTS descriptors.
type fdReader struct {
	c   *net.UnixConn
	q   *fdQueue
	oob []byte
}

func newFDReader(c net.Conn, q *fdQueue) interface{ Read([]byte) (int, error) } {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return c
	}
	return &fdReader{c: uc, q: q, oob: make([]byte, syscall.CmsgSpace(253*4))}
}

func (r *fdReader) Read(p []byte) (int, error) {
	n, oobn, _, _, err := r.c.ReadMsgUnix(p, r.oob)
	if n < 0 {
		n = 0
	}
	if oobn > 0 {
		if msgs, perr := syscall.ParseSocketControlMessage(r.oob[:oobn]); perr == nil {
			for _, m := range msgs {
				if fds, err := syscall.ParseUnixRights(&m); err == nil {
					for _, fd := range fds {
						syscall.CloseOnExec(fd)
					}
					r.q.push(fds)
				}
			}
		}
	}
	return n, err
}

func canPassFDs(c net.Conn) bool {
	_, ok := c.(*net.UnixConn)
	return ok
}

func writeWithFDs(c net.Conn, b []byte, fds []int) error {
	uc := c.(*net.UnixConn)
	n, _, err := uc.WriteMsgUnix(b, syscall.UnixRights(fds...), nil)
	if err == nil && n < len(b) {
		_, err = uc.Write(b[n:])
	}
	return err
}
