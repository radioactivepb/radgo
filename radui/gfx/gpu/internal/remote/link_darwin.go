//go:build arm64

package remote

import (
	"os"
	"os/exec"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/objc"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/mach"
)

// doorVariable is the environment variable with the key to the app's door.
const doorVariable = "RADGO_GPU_DOOR"

// takeLimit is how long a message with a handle may take that the app sent
// before the order that needs it.
const takeLimit = 5 * time.Second

// handle is a right to a Mach port. Its owner drops it.
type handle = mach.Right

// link sends handles as Mach messages, whose numbers are the tokens.
type link struct {
	inbox *mach.Inbox // the helper's

	mu     sync.Mutex // the app closes it when the helper ends
	door   *mach.Door // until the helper has come through it
	port   *mach.Port
	closed bool
}

func prepare(*exec.Cmd) (*link, error) {
	door, err := mach.Open()
	if err != nil {
		return nil, err
	}
	return &link{door: door}, nil
}

func (l *link) start(c *exec.Cmd) error {
	return l.door.Start(func(key string) error {
		c.Env = append(c.Env, doorVariable+"="+key)
		return c.Start()
	})
}

func (l *link) connect(pid int, limit time.Duration) error {
	for end := time.Now().Add(limit); ; {
		done, err := l.look(pid, min(time.Until(end), 20*time.Millisecond))
		if done || time.Now().After(end) {
			return err
		}
	}
}

// look waits for the helper for a moment.
func (l *link) look(pid int, limit time.Duration) (done bool, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return true, mach.ErrEnded
	}
	if l.port, err = l.door.Accept(pid, limit); err != nil {
		return false, err
	}
	l.door.Close()
	return true, nil
}

func accept() (*link, error) {
	key := os.Getenv(doorVariable)
	os.Unsetenv(doorVariable)
	inbox, err := mach.Knock(key)
	if err != nil {
		return nil, err
	}
	if err := objc.Framework("IOSurface"); err != nil {
		return nil, err
	}
	_ = mach.Urgent() // it only makes it faster
	return &link{inbox: inbox}, nil
}

func (l *link) pass(h handle) (uint64, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return 0, mach.ErrEnded
	}
	return l.port.Send(h)
}

func (l *link) take(token uint64) (handle, error) { return l.inbox.Take(token, takeLimit) }

func (l *link) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	l.closed = true
	if l.door != nil {
		l.door.Close()
	}
	if l.port != nil {
		l.port.Close()
	}
	if l.inbox != nil {
		l.inbox.Close()
	}
}

// memory is shared by the app and the helper.
type memory struct{ *mach.Memory }

func newMemory(n int) (*memory, error) {
	m, err := mach.NewMemory(n)
	if err != nil {
		return nil, err
	}
	return &memory{m}, nil
}

func openMemory(h handle, n int) (*memory, error) {
	m, err := mach.OpenMemory(h, n)
	if err != nil {
		h.Drop()
		return nil, err
	}
	return &memory{m}, nil
}

func (m *memory) bytes() []byte  { return m.Bytes() }
func (m *memory) handle() handle { return m.Right() }
func (m *memory) close()         { m.Close() }
