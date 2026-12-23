//go:build linux || darwin

package filesync

import (
	"errors"
	"syscall"
	"testing"
	"time"
)

// TestNamedPipe: opening a pipe would wait for a writer for ever.
func TestNamedPipe(t *testing.T) {
	p := newPair(t, nil)
	if err := syscall.Mkfifo(p.a.p("pipe"), 0o644); err != nil {
		t.Skip(err)
	}
	p.write(p.a, "x=1")
	p.write(p.b, "pipe=2")
	done := make(chan *Result)
	go func() {
		r, _ := p.s.Sync(ctx)
		done <- r
	}()
	select {
	case r := <-done:
		if !has(r.Skipped, A, "pipe", ErrSpecial) {
			t.Errorf("%+v", r)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("still waiting")
	}
	p.want(p.b, "x=1", "pipe=2")
}

// TestPipeSwappedIn: the file becomes a pipe between the look and the open.
func TestPipeSwappedIn(t *testing.T) {
	p := newPair(t, nil)
	p.write(p.a, "x=1")
	l, err := p.folder(p.a).open()
	if err != nil {
		t.Fatal(err)
	}
	defer l.close()
	n, err := l.lstat("x")
	if err != nil {
		t.Fatal(err)
	}
	p.a.removeAll("x")
	if err := syscall.Mkfifo(p.a.p("x"), 0o644); err != nil {
		t.Skip(err)
	}
	if _, err := l.open("x", n); !errors.Is(err, ErrChanged) {
		t.Errorf("open: %v", err)
	}
}
