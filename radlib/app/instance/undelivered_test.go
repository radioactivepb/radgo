package instance

import (
	"context"
	"errors"
	"net"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

// startDirs points Start, which has no Options, at a directory of t's.
func startDirs(t *testing.T) {
	t.Helper()
	dir := testDir(t)
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("TMPDIR", dir)
	t.Setenv("TMP", dir) // Windows
}

// connections accepts on the socket of id, whose lock the caller has, in
// place of the instance, and gives each connection to serve.
func connections(t *testing.T, inst *Instance, serve func(net.Conn)) {
	t.Helper()
	inst.ln.Close()
	os.Remove(inst.sock)
	ln, err := net.Listen("unix", inst.sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			serve(c)
		}
	}()
}

// The running instance quits, without taking the message, while a second
// launch hands it a file. The second launch then is the instance: nobody
// else is left to open the file.
func TestStartTakesOverFromEndingInstance(t *testing.T) {
	const id = "org.example.Ending"
	startDirs(t)
	first, err := Lock(id, nil)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(100*time.Millisecond, func() { first.Close() })
	second, err := Start(id, []string{"report.txt"})
	if err != nil {
		t.Fatalf("nobody has report.txt, and no instance runs: %v (matches ErrRunning: %v)", err, errors.Is(err, ErrRunning))
	}
	defer second.Close()
	go func() {
		for m := range second.Messages() {
			m.Reply([]byte("second"))
		}
	}()
	if r, err := Call(context.Background(), id, nil, Message{}); err != nil || string(r) != "second" {
		t.Errorf("a third launch reaches %q, %v", r, err)
	}
}

// The other instance holds the lock but does not take the message: the
// error must not match ErrRunning, on which programs exit as if it had.
func TestStartNotDelivered(t *testing.T) {
	const id = "org.example.Deaf"
	startDirs(t)
	first, err := Lock(id, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	var n atomic.Int32
	connections(t, first, func(c net.Conn) { n.Add(1); c.Close() })
	second, err := Start(id, []string{"report.txt"})
	if second != nil {
		second.Close()
		t.Fatal("two instances run")
	}
	if err == nil || errors.Is(err, ErrRunning) {
		t.Errorf("not delivered, but Start says %v", err)
	}
	if n := n.Load(); n != 1 {
		t.Errorf("the message was sent %d times, want once", n)
	}
}
