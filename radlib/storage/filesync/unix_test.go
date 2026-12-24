//go:build linux || darwin

package filesync

import (
	"errors"
	"fmt"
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

// TestFewFilesAllowed: a low limit of open files makes a sync slower, not
// impossible.
func TestFewFilesAllowed(t *testing.T) {
	p := newPair(t, nil)
	for i := range 300 {
		p.write(p.a, fmt.Sprintf("d%d/e/%d=%d", i%100, i, i))
	}
	var old syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &old); err != nil {
		t.Skip(err)
	}
	low := old
	low.Cur = 40
	if err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &low); err != nil {
		t.Skip(err)
	}
	defer syscall.Setrlimit(syscall.RLIMIT_NOFILE, &old)
	r, err := p.s.Sync(ctx)
	if err != nil || len(r.Failed) != 0 {
		t.Fatalf("Sync: %v, %v", r.Failed, err)
	}
	if r, err = p.s.Sync(ctx); err != nil || len(r.Done) != 0 {
		t.Errorf("second Sync: %v, %v", r.Done, err)
	}
}

// A read-only file system says so with an error of its own, not "permission
// denied" (#302).
func TestNoMarkerOnReadOnly(t *testing.T) { noMarkerAnyMore(t, syscall.EROFS) }
