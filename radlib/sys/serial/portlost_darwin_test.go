package serial

import (
	"errors"
	"io"
	"os"
	"syscall"
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/pty"
)

// A revoked pseudo-terminal stands in for a device that has gone: every
// method reports a lost port, and Read's error matches io.EOF too.
// (Closing the pty's other end does not do: macOS goes on answering most
// requests then.)
func TestPortLostAfterRevoke(t *testing.T) {
	m, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	defer tty.Close()
	p, err := Open(tty.Name(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	calls := portCalls(p)
	calls["Write"] = func() error { _, err := p.Write([]byte("x")); return err }
	for name, f := range calls {
		if err := f(); errors.Is(err, ErrPortLost) {
			t.Errorf("%s before: %v", name, err)
		}
	}
	calls["Drain"] = p.Drain // not before: nobody reads the other end
	if err := syscall.Revoke(tty.Name()); err != nil {
		t.Skip("revoke:", err)
	}
	for name, f := range calls {
		if err := f(); !errors.Is(err, ErrPortLost) {
			t.Errorf("%s after revoke: %v, want ErrPortLost", name, err)
		}
	}
	if n, err := p.Read(make([]byte, 4)); n != 0 || !errors.Is(err, ErrPortLost) || !errors.Is(err, io.EOF) {
		t.Errorf("Read after revoke: n=%d err=%v, want ErrPortLost and io.EOF", n, err)
	}
	p.Close()
	for name, f := range calls {
		if err := f(); !errors.Is(err, os.ErrClosed) || errors.Is(err, ErrPortLost) {
			t.Errorf("%s after Close: %v, want os.ErrClosed", name, err)
		}
	}
}
