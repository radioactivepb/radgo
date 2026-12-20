//go:build linux || darwin

package termtest

import (
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/pty"
	"git.radon.win/radon/radgo/radlib/text/vt"
)

// Term is a pty with a screen. The program side is TTY; the test types
// with Type and reads the screen with Lines and Cursor.
type Term struct {
	PTM, TTY *os.File
	mu       sync.Mutex
	screen   *vt.Screen
	done     chan struct{}
	t        testing.TB
	drop     func([]byte) bool
	raw      []byte // all output, for failure messages
}

// New opens a pty of cols by rows cells with a screen to match. opt may
// set screen options (such as grapheme clustering); its OnReply is
// replaced so the screen's answers to queries go back to the program.
// The pty is closed when the test ends.
func New(t testing.TB, cols, rows int, opt *vt.Options) *Term {
	t.Helper()
	ptm, tty, err := pty.Open()
	if err != nil {
		t.Skip("no pty:", err)
	}
	if err := pty.SetSize(ptm, pty.Winsize{Col: uint16(cols), Row: uint16(rows)}); err != nil {
		t.Fatal(err)
	}
	var o vt.Options
	if opt != nil {
		o = *opt
	}
	tm := &Term{PTM: ptm, TTY: tty, done: make(chan struct{}), t: t}
	o.OnReply = func(b []byte) {
		if tm.drop == nil || !tm.drop(b) {
			ptm.Write(b)
		}
	}
	tm.screen = vt.NewScreen(cols, rows, &o)
	go func() {
		defer close(tm.done)
		buf := make([]byte, 4096)
		for {
			n, err := ptm.Read(buf)
			if n > 0 {
				tm.mu.Lock()
				if len(tm.raw) < 1<<20 {
					tm.raw = append(tm.raw, buf[:n]...)
				}
				tm.screen.Write(buf[:n])
				tm.mu.Unlock()
			}
			if err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() {
		tty.Close()
		ptm.Close()
		<-tm.done
	})
	return tm
}

// DropReplies makes the screen keep the answers for which f returns
// true, as a terminal that does not know a query would. Call it before
// the program queries.
func (tm *Term) DropReplies(f func([]byte) bool) {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	tm.drop = f
}

// Type writes s as if typed on the keyboard.
func (tm *Term) Type(s string) {
	tm.t.Helper()
	if _, err := io.WriteString(tm.PTM, s); err != nil {
		tm.t.Fatal(err)
	}
}

// Lines returns the screen's rows as text, without trailing spaces.
func (tm *Term) Lines() []string {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	_, rows := tm.size()
	out := make([]string, rows)
	for y := range rows {
		var b strings.Builder
		for _, c := range tm.screen.Line(y) {
			b.WriteString(tm.screen.CellText(c))
		}
		out[y] = strings.TrimRight(b.String(), " \x00")
	}
	return out
}

func (tm *Term) size() (int, int) { return tm.screen.Size() }

// Raw returns the program's output so far (up to 1 MiB), for failure
// messages.
func (tm *Term) Raw() []byte {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	return append([]byte(nil), tm.raw...)
}

// Cursor returns the screen's cursor cell.
func (tm *Term) Cursor() (x, y int) {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	return tm.screen.Cursor()
}

// Screen calls f with the screen locked, for checks Lines does not cover.
func (tm *Term) Screen(f func(*vt.Screen)) {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	f(tm.screen)
}

// Resize changes the pty and the screen size (the screen reflows).
func (tm *Term) Resize(cols, rows int) {
	tm.mu.Lock()
	tm.screen.Resize(cols, rows)
	tm.mu.Unlock()
	if err := pty.SetSize(tm.PTM, pty.Winsize{Col: uint16(cols), Row: uint16(rows)}); err != nil {
		tm.t.Fatal(err)
	}
}

// WaitFor waits until cond holds for the screen's text, or fails the test
// after timeout with the screen in the message.
func (tm *Term) WaitFor(timeout time.Duration, what string, cond func(lines []string) bool) {
	tm.t.Helper()
	end := time.Now().Add(timeout)
	for {
		l := tm.Lines()
		if cond(l) {
			return
		}
		if time.Now().After(end) {
			tm.t.Fatalf("timed out waiting for %s; screen:\n%s", what, strings.Join(l, "\n"))
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// WaitText waits until some row contains s.
func (tm *Term) WaitText(timeout time.Duration, s string) {
	tm.t.Helper()
	tm.WaitFor(timeout, strconv.Quote(s), func(lines []string) bool {
		for _, l := range lines {
			if strings.Contains(l, s) {
				return true
			}
		}
		return false
	})
}
