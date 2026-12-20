package wayland

import (
	"os"
	"syscall"
	"testing"
)

// openFDs counts this process's open file descriptors.
func openFDs(t *testing.T) int {
	t.Helper()
	ents, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Skipf("no /proc/self/fd: %v", err)
	}
	return len(ents)
}

// TestZombieClosesFDs checks with /proc/self/fd that the fds carried by
// many events for a destroyed source are all closed, not just taken off
// the queue: after the events are dispatched the process holds no more
// fds than before they arrived (#64).
func TestZombieClosesFDs(t *testing.T) {
	const events = 8
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	client := fileConn(t, fds[0])
	server := fileConn(t, fds[1])
	defer server.Close()
	c := NewConn(client).conn
	defer c.Close()

	s := &DataSource{}
	c.Register(&s.Proxy, s)
	s.OnSend = func(string, int) { t.Error("send handled after destroy") }
	kb := &Keyboard{}
	c.Register(&kb.Proxy, kb)
	done := false
	kb.OnRepeatInfo = func(int32, int32) { done = true }
	if err := s.Destroy(); err != nil {
		t.Fatal(err)
	}

	// One send("a", pipe) per event, each pipe's write end passed to
	// the destroyed source; then repeat_info to a live keyboard to mark
	// the end of the batch.
	var reads []int
	defer func() {
		for _, r := range reads {
			syscall.Close(r)
		}
	}()
	before := openFDs(t)
	for i := 0; i < events; i++ {
		var p [2]int
		if err := syscall.Pipe2(p[:], syscall.O_CLOEXEC|syscall.O_NONBLOCK); err != nil {
			t.Fatal(err)
		}
		reads = append(reads, p[0])
		var e Encoder
		e.String("a")
		_, _, err := server.WriteMsgUnix(msg(s.ID(), 1, e.buf), syscall.UnixRights(p[1]), nil)
		syscall.Close(p[1])
		if err != nil {
			t.Fatal(err)
		}
	}
	end := msg(kb.ID(), 5, order.AppendUint32(order.AppendUint32(nil, 25), 600))
	if _, err := server.Write(end); err != nil {
		t.Fatal(err)
	}
	for !done {
		if err := c.Dispatch(); err != nil {
			t.Fatal(err)
		}
	}
	// Only the read ends we hold were added since before.
	if got, want := openFDs(t), before+events; got != want {
		t.Errorf("open fds = %d, want %d: %d fds of dropped events leaked", got, want, got-want)
	}
	if len(c.rfds) != 0 {
		t.Errorf("%d fds left unclaimed", len(c.rfds))
	}
	for i, r := range reads {
		var one [1]byte
		if n, err := syscall.Read(r, one[:]); n != 0 || err != nil {
			t.Errorf("pipe %d: read = %d, %v; want end of file", i, n, err)
		}
	}
}
