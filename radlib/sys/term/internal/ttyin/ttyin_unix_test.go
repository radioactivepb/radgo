//go:build linux || darwin

package ttyin

import (
	"context"
	"errors"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/pty"
	"git.radon.win/radon/radgo/radlib/sys/term"
)

func TestRead(t *testing.T) {
	ptm, tty, err := pty.Open()
	if err != nil {
		t.Skip("no pty:", err)
	}
	defer ptm.Close()
	defer tty.Close()
	st, err := term.MakeRaw(tty)
	if err != nil {
		t.Fatal(err)
	}
	defer term.Restore(tty, st)
	r, err := New(tty)
	if err != nil {
		t.Fatal(err)
	}

	// Cancellation with nothing to read.
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	buf := make([]byte, 16)
	start := time.Now()
	if _, err := r.Read(ctx, buf); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Read after deadline: %v", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("cancel took %v", d)
	}

	// Input typed after a cancelled read is not lost.
	ptm.Write([]byte("hi"))
	n, err := r.Read(context.Background(), buf)
	if err != nil || string(buf[:n]) != "hi" {
		t.Fatalf("Read = %q, %v", buf[:n], err)
	}

	// Discard drops input not yet read.
	ptm.Write([]byte("drop"))
	time.Sleep(20 * time.Millisecond)
	r.Discard()
	ptm.Write([]byte("keep"))
	n, err = r.Read(context.Background(), buf)
	if err != nil || string(buf[:n]) != "keep" {
		t.Fatalf("Read after Discard = %q, %v", buf[:n], err)
	}

	// Close from another goroutine ends a running Read.
	done := make(chan error)
	go func() {
		_, err := r.Read(context.Background(), buf)
		done <- err
	}()
	time.Sleep(20 * time.Millisecond)
	r.Close()
	select {
	case err := <-done:
		if !errors.Is(err, ErrClosed) {
			t.Fatalf("Read after Close: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not end Read")
	}
	if _, err := r.Read(context.Background(), buf); !errors.Is(err, ErrClosed) {
		t.Fatalf("Read on a closed Reader: %v", err)
	}
}
