package instance

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// failingListener fails Accept while failing is set, as a process that is
// out of file descriptors does.
type failingListener struct {
	net.Listener
	failing atomic.Bool
	fails   atomic.Int32
	waits   atomic.Int32 // how often Accept got past failing
}

func (l *failingListener) Accept() (net.Conn, error) {
	if l.failing.Load() {
		l.fails.Add(1)
		return nil, errors.New("accept4: too many open files")
	}
	l.waits.Add(1)
	return l.Listener.Accept()
}

// A failed Accept does not end the instance, which still holds the lock:
// it tries again, not too often, and Close does not wait for that.
func TestAcceptFails(t *testing.T) {
	const id = "org.example.Accept"
	o := &Options{Dir: testDir(t)}
	_, sock, err := paths(id, o)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	l := &failingListener{Listener: ln}
	l.failing.Store(true)
	inst := &Instance{ln: l, sock: sock, messages: make(chan *Message), done: make(chan struct{})}
	inst.wg.Add(1)
	go inst.accept()
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		for m := range inst.Messages() {
			m.Reply([]byte("ok"))
		}
	}()

	time.Sleep(300 * time.Millisecond)
	select {
	case <-ended:
		t.Fatal("a failed Accept closed Messages, though Close was not called")
	default:
	}
	if n := l.fails.Load(); n < 2 || n > 10 {
		t.Errorf("Accept failed %d times in 300 ms, want a few", n)
	}
	l.failing.Store(false)
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(10*time.Second, 40*time.Second))
	defer cancel()
	if reply, err := Call(ctx, id, o, Message{}); err != nil || string(reply) != "ok" {
		t.Errorf("after the shortage: reply %q, %v", reply, err)
	}

	// Close while Accept fails. It has to wait for the next caller first, or
	// it fails before that one comes.
	for l.waits.Load() < 2 && ctx.Err() == nil {
		time.Sleep(time.Millisecond)
	}
	l.failing.Store(true)
	if _, err := Call(ctx, id, o, Message{}); err != nil { // lets the waiting Accept return
		t.Error(err)
	}
	start := time.Now()
	inst.Close()
	<-ended
	if d := time.Since(start); d > testutil.Scale(500*time.Millisecond) {
		t.Errorf("Close took %v", d)
	}
}
