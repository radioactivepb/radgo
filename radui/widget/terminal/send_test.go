package terminal

import (
	"io"
	"strings"
	"testing"
)

// stuck is a program that reads nothing until it is closed.
type stuck struct{ done chan struct{} }

func (s stuck) Read([]byte) (int, error)  { <-s.done; return 0, io.EOF }
func (s stuck) Write([]byte) (int, error) { <-s.done; return 0, io.ErrClosedPipe }
func (s stuck) Close() error              { close(s.done); return nil }

// TestSendTaken checks that Send and Paste tell when nothing was sent.
func TestSendTaken(t *testing.T) {
	v := NewView(nil)
	if v.Send([]byte("x")) || v.Paste("x") {
		t.Error("taken without a program")
	}
	v.Attach(stuck{make(chan struct{})})
	if !v.Send([]byte("x")) || !v.Paste("x") || !v.Paste("") {
		t.Error("not taken")
	}
	waiting := func() int { v.out.mu.Lock(); defer v.out.mu.Unlock(); return len(v.out.buf) }
	if v.Paste(strings.Repeat("x", maxInput+1)) {
		t.Error("a paste over the limit was taken")
	}
	if n := waiting(); n > 2 {
		t.Errorf("%d bytes of it wait", n)
	}
	v.Close()
	if v.Send([]byte("x")) {
		t.Error("taken after Close")
	}
}
