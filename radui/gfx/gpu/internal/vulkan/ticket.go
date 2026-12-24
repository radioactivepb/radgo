//go:build linux && (amd64 || arm64)

package vulkan

import (
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// ticket is a [device.Ticket]: a sync_file, or nothing if the frame was
// done when Submit returned.
type ticket struct {
	mu      sync.Mutex
	fd      int // -1 if there is none
	done    bool
	waiting int // goroutines that use fd
}

func (t *ticket) Done() bool { return t.Wait(0) }

func (t *ticket) Wait(timeout time.Duration) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.fd < 0 || t.done {
		return true
	}
	t.waiting++
	t.mu.Unlock()
	ok := poll(t.fd, timeout)
	t.mu.Lock()
	t.waiting--
	t.done = t.done || ok
	t.tidy()
	return t.done
}

// tidy closes the descriptor when nobody needs it.
func (t *ticket) tidy() {
	if t.done && t.waiting == 0 && t.fd >= 0 {
		syscall.Close(t.fd)
		t.fd = -1
	}
}

// finish forgets the frame when the device is closed.
func (t *ticket) finish() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.done = true
	t.tidy()
}

// poll waits until a sync_file is signalled.
func poll(fd int, timeout time.Duration) bool {
	end := time.Now().Add(timeout)
	const in = 1
	for {
		p := struct {
			fd              int32
			events, revents int16
		}{fd: int32(fd), events: in}
		ts := syscall.NsecToTimespec(max(0, int64(time.Until(end))))
		n, _, e := syscall.Syscall6(syscall.SYS_PPOLL, uintptr(unsafe.Pointer(&p)), 1, uintptr(unsafe.Pointer(&ts)), 0, 0, 0)
		if e != syscall.EINTR {
			return e == 0 && n == 1
		}
	}
}
