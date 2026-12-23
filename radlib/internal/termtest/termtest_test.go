//go:build linux || darwin

package termtest

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/term"
)

func TestTerm(t *testing.T) {
	tm := New(t, 20, 4, nil)
	st, err := term.MakeRaw(tm.TTY)
	if err != nil {
		t.Fatal(err)
	}
	defer term.Restore(tm.TTY, st)
	tm.TTY.Write([]byte("hello\r\nworld\x1b[c"))
	tm.WaitText(2*time.Second, "world")
	if l := tm.Lines(); l[0] != "hello" || l[1] != "world" {
		t.Errorf("lines %q", l)
	}
	// The screen answered the DA1 query through the pty.
	buf := make([]byte, 64)
	tm.TTY.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, _ := tm.TTY.Read(buf)
	if n == 0 || buf[0] != 0x1b {
		t.Errorf("no DA1 reply: %q", buf[:n])
	}
	tm.Resize(10, 4)
	tm.WaitText(time.Second, "world")
}
