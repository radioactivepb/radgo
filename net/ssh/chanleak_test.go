package ssh

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"
)

// numChans returns how many channels c still tracks.
func numChans(c *Client) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.chans)
}

// openAsync starts OpenSessionContext and returns its result channel.
func openAsync(c *Client) <-chan error {
	done := make(chan error, 1)
	go func() {
		_, err := c.OpenSessionContext(context.Background())
		done <- err
	}()
	return done
}

// waitGoroutines waits until at most n goroutines run, failing the test
// if that does not happen within stuck (a hang detector, not a timing
// assertion).
func waitGoroutines(t *testing.T, n int) {
	t.Helper()
	deadline := time.Now().Add(stuck)
	for runtime.NumGoroutine() > n {
		if time.Now().After(deadline) {
			t.Fatalf("goroutines: %d, want at most %d", runtime.NumGoroutine(), n)
		}
		time.Sleep(time.Millisecond)
	}
}

// TestOpenSessionFailureForgetsChannel (#204): an OPEN_FAILURE reply
// removes the channel from c.chans, and repeated failures leak neither
// map entries nor goroutines.
func TestOpenSessionFailureForgetsChannel(t *testing.T) {
	c, s := newFakeClient(t)
	before := runtime.NumGoroutine()
	for i := 0; i < 20; i++ {
		done := openAsync(c)
		p := s.next(t, msgChannelOpen)
		r := &rd{b: p[1:]}
		r.str()
		local := r.u32()
		s.send(t, buf{msgChannelOpenFailure}.u32(local).u32(1).str("administratively prohibited").str(""))
		if err := recv(t, done, "OpenSessionContext"); err == nil {
			t.Fatal("OpenSessionContext succeeded after OPEN_FAILURE")
		}
	}
	if n := numChans(c); n != 0 {
		t.Fatalf("%d channels left in c.chans after failed opens", n)
	}
	waitGoroutines(t, before)

	// The client still works after the failures.
	openChannel(t, c, s, 1<<20)
	if n := numChans(c); n != 1 {
		t.Fatalf("%d channels in c.chans, want 1", n)
	}
}

// TestOpenSessionWriteErrorForgetsChannel (#204): a failed write of the
// CHANNEL_OPEN request does not leave the channel in c.chans.
func TestOpenSessionWriteErrorForgetsChannel(t *testing.T) {
	c, _ := newFakeClient(t)
	// Writes fail at once; reads (the client loop) keep blocking.
	if err := c.t.conn.SetWriteDeadline(time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	if err := recv(t, openAsync(c), "OpenSessionContext"); err == nil {
		t.Fatal("OpenSessionContext succeeded with a failing write")
	}
	if n := numChans(c); n != 0 {
		t.Fatalf("%d channels left in c.chans after a failed write", n)
	}
}

// TestOpenSessionConnFailureForgetsChannel (#204): a connection that
// fails while OpenSessionContext waits does not leave the channel in
// c.chans.
func TestOpenSessionConnFailureForgetsChannel(t *testing.T) {
	c, s := newFakeClient(t)
	done := openAsync(c)
	s.next(t, msgChannelOpen)
	s.conn.Close()
	if err := recv(t, done, "OpenSessionContext"); err == nil {
		t.Fatal("OpenSessionContext succeeded on a failed connection")
	}
	if n := numChans(c); n != 0 {
		t.Fatalf("%d channels left in c.chans after a connection failure", n)
	}
}

// waitChans waits until c tracks n channels, failing the test if that
// does not happen within stuck (the client loop handles packets
// asynchronously; this is a hang detector, not a timing assertion).
func waitChans(t *testing.T, c *Client, n int) {
	t.Helper()
	deadline := time.Now().Add(stuck)
	for numChans(c) != n {
		if time.Now().After(deadline) {
			t.Fatalf("%d channels in c.chans, want %d", numChans(c), n)
		}
		time.Sleep(time.Millisecond)
	}
}

// TestOpenFailureAfterConfirmFails (#204 review): an OPEN_FAILURE for a
// channel that is already confirmed is a protocol violation that fails
// the connection; it must not silently drop the live channel.
func TestOpenFailureAfterConfirmFails(t *testing.T) {
	c, s := newFakeClient(t)
	ch := openChannel(t, c, s, 1<<20)
	s.send(t, buf{msgChannelOpenFailure}.u32(ch.local).u32(1).str("late").str(""))
	done := make(chan error, 1)
	go func() {
		_, err := ch.Read(make([]byte, 8))
		done <- err
	}()
	err := recv(t, done, "Read after OPEN_FAILURE")
	if err == nil || !strings.Contains(err.Error(), "open failure after confirmation") {
		t.Fatalf("Read: %v, want the protocol error", err)
	}
	if _, err := c.OpenSession(); err == nil {
		t.Fatal("OpenSession succeeded on a failed connection")
	}
}

// TestOpenSessionCancelForgets (#204 review): after a cancelled open, a
// late OPEN_FAILURE removes the channel, and so does the peer's CLOSE
// after a late confirmation.
func TestOpenSessionCancelForgets(t *testing.T) {
	c, s := newFakeClient(t)
	cancelled := func() uint32 {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, err := c.OpenSessionContext(ctx)
			done <- err
		}()
		p := s.next(t, msgChannelOpen)
		cancel()
		if err := recv(t, done, "OpenSessionContext"); !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, want context.Canceled", err)
		}
		r := &rd{b: p[1:]}
		r.str()
		return r.u32()
	}

	// Late OPEN_FAILURE.
	local := cancelled()
	if n := numChans(c); n != 1 {
		t.Fatalf("%d channels after a cancelled open, want 1", n)
	}
	s.send(t, buf{msgChannelOpenFailure}.u32(local).u32(2).str("connect failed").str(""))
	waitChans(t, c, 0)

	// Late confirmation, our CLOSE, then the peer's CLOSE.
	local = cancelled()
	s.send(t, buf{msgChannelOpenConfirm}.u32(local).u32(9).u32(1<<20).u32(1<<15))
	s.next(t, msgChannelClose)
	if n := numChans(c); n != 1 {
		t.Fatalf("%d channels before the peer's CLOSE, want 1", n)
	}
	s.send(t, buf{msgChannelClose}.u32(local))
	waitChans(t, c, 0)
}
