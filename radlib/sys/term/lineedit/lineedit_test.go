//go:build linux || darwin

package lineedit

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/termtest"
)

const wait = 3 * time.Second

type result struct {
	line string
	err  error
}

type session struct {
	t  *testing.T
	tm *termtest.Term
	e  *Editor
}

func newSession(t *testing.T, cols, rows int, opt *Options, dropDECRPM bool) *session {
	t.Helper()
	t.Setenv("TERM", "xterm-256color")
	tm := termtest.New(t, cols, rows, nil)
	if dropDECRPM {
		tm.DropReplies(func(b []byte) bool { return strings.HasSuffix(string(b), "$y") })
	}
	o := Options{Prompt: "> "}
	if opt != nil {
		o = *opt
	}
	o.In, o.Out = tm.TTY, tm.TTY
	e, err := New(&o)
	if err != nil {
		t.Fatal(err)
	}
	if e.plain {
		t.Fatal("editor is plain on a pty")
	}
	t.Cleanup(func() { e.Close() })
	return &session{t, tm, e}
}

func (s *session) read(ctx context.Context) chan result {
	ch := make(chan result, 1)
	go func() {
		l, err := s.e.ReadLine(ctx)
		ch <- result{l, err}
	}()
	return ch
}

func (s *session) result(ch chan result) result {
	s.t.Helper()
	select {
	case r := <-ch:
		return r
	case <-time.After(wait):
		s.t.Fatalf("ReadLine did not return; screen:\n%s\noutput: %q", strings.Join(s.tm.Lines(), "\n"), s.tm.Raw())
	}
	return result{}
}

// typeWait types s and waits until the screen has a row with want.
func (s *session) typeWait(in, want string) {
	s.t.Helper()
	s.tm.Type(in)
	s.tm.WaitText(wait, want)
}

func (s *session) line(y int) string { return s.tm.Lines()[y] }

func TestBasic(t *testing.T) {
	s := newSession(t, 40, 6, nil, false)
	ch := s.read(context.Background())
	s.tm.WaitText(wait, ">")
	s.typeWait("hello", "> hello")
	s.tm.Type("\r")
	if r := s.result(ch); r.err != nil || r.line != "hello" {
		t.Fatalf("got %q, %v", r.line, r.err)
	}
	if x, y := s.tm.Cursor(); x != 0 || y != 1 {
		t.Errorf("cursor after Enter at %d,%d", x, y)
	}
}

func TestEditingKeys(t *testing.T) {
	tests := []struct {
		keys, want string
	}{
		{"abc\x1b[D\x1b[DX", "aXbc"},
		{"abc\x01Y\x05Z", "YabcZ"},                  // Ctrl+A, Ctrl+E
		{"abc\x02\x02\x04", "ac"},                   // Ctrl+B, Ctrl+D
		{"abc\x1b[H\x1b[3~", "bc"},                  // Home, Delete
		{"one two\x17", "one "},                     // Ctrl+W
		{"one two\x17\x19\x19", "one twotwo"},       // Ctrl+Y twice
		{"one two\x01\x0b", ""},                     // Ctrl+K from the start
		{"one two\x02\x02\x15", "wo"},               // Ctrl+U
		{"ab\x14", "ba"},                            // Ctrl+T at the end
		{"abc\x02\x14", "acb"},                      // Ctrl+T inside
		{"one two\x1bb\x1bd", "one "},               // Alt+B, Alt+D
		{"one two\x01\x1bfX", "oneX two"},           // Alt+F
		{"one two\x1b\x7f", "one "},                 // Alt+Backspace
		{"one two\x1b[1;5DX", "one Xtwo"},           // Ctrl+Left
		{"abc\x7f\x08", "a"},                        // Backspace, Ctrl+H
		{"ab\x17cd\x1f", "c"[:0] + ""},              // undo the typing after Ctrl+W
		{"x\x1b[200~p\r\nq\tr\x1b[201~", "xp\nq r"}, // paste
		{"a\x1b\rb", "a\nb"},                        // Alt+Enter
		{"\x1b[A\x1b[Bok", "ok"},                    // arrows on one line do nothing
		{"ab\x1b\rcd\x1b[Ax", "abx\ncd"},            // Up keeps the column
		{"abc\x1b\rd\x1b[Ax", "axbc\nd"},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%q", tt.keys), func(t *testing.T) {
			s := newSession(t, 40, 6, nil, false)
			ch := s.read(context.Background())
			s.tm.WaitText(wait, ">")
			s.tm.Type(tt.keys)
			time.Sleep(20 * time.Millisecond)
			s.tm.Type("\x1b[1;2P\r") // a key the editor ignores (Shift+F1) ends any ESC wait
			r := s.result(ch)
			if r.err != nil || r.line != tt.want {
				t.Errorf("got %q, %v; want %q", r.line, r.err, tt.want)
			}
		})
	}
}

func TestGraphemes(t *testing.T) {
	for _, drop := range []bool{false, true} {
		s := newSession(t, 40, 6, nil, drop)
		ch := s.read(context.Background())
		s.tm.WaitText(wait, ">")
		family := "\U0001F468\u200D\U0001F469\u200D\U0001F467"
		s.tm.Type("a" + family + "b")
		s.tm.WaitText(wait, "b")
		x0, _ := s.tm.Cursor()
		want := 2 + 1 + 2 + 1 // prompt, a, family as one cluster, b
		if drop {
			want = 2 + 1 + 6 + 1 // without mode 2027: per code point
		}
		if x0 != want {
			t.Errorf("drop=%v: cursor at %d, want %d", drop, x0, want)
		}
		s.tm.Type("\x1b[D\x1b[D\x7f\r")
		if r := s.result(ch); r.line != family+"b" {
			t.Errorf("drop=%v: Left steps by cluster: got %q", drop, r.line)
		}
	}
}

func TestWrapAndResize(t *testing.T) {
	s := newSession(t, 20, 8, nil, false)
	ch := s.read(context.Background())
	s.tm.WaitText(wait, ">")
	text := strings.Repeat("0123456789", 4)
	s.typeWait(text, "6789")
	l := s.tm.Lines()
	if l[0] != "> 012345678901234567" || l[1] != "89012345678901234567" || l[2] != "89" {
		t.Fatalf("wrapped:\n%s", strings.Join(l, "\n"))
	}
	s.tm.Resize(10, 8)
	// The pty is not this process's controlling terminal, so send the
	// resize signal by hand.
	syscall.Kill(os.Getpid(), syscall.SIGWINCH)
	time.Sleep(100 * time.Millisecond)
	s.tm.Type("!")
	s.tm.WaitText(wait, "89!")
	l = s.tm.Lines()
	n := 0
	for _, row := range l {
		if row != "" {
			n++
		}
	}
	if l[0] != "> 01234567" || n != 5 {
		t.Errorf("after resize to 10 columns:\n%s", strings.Join(l, "\n"))
	}
	s.tm.Type("\r")
	if r := s.result(ch); r.line != text+"!" {
		t.Errorf("got %q", r.line)
	}
}

func TestWriterAbove(t *testing.T) {
	s := newSession(t, 30, 6, nil, false)
	ch := s.read(context.Background())
	s.typeWait("abc", "> abc")
	done := make(chan bool)
	go func() {
		fmt.Fprintf(s.e.Writer(), "log one\nlog two\n")
		close(done)
	}()
	<-done
	s.tm.WaitText(wait, "log two")
	l := s.tm.Lines()
	if l[0] != "log one" || l[1] != "log two" || l[2] != "> abc" {
		t.Errorf("screen:\n%s", strings.Join(l, "\n"))
	}
	s.tm.Type("d\r")
	if r := s.result(ch); r.line != "abcd" {
		t.Errorf("got %q", r.line)
	}
}

func TestNeedMore(t *testing.T) {
	opt := &Options{Prompt: "> ", ContinuationPrompt: ". ", NeedMore: func(s string) bool { return strings.HasSuffix(s, "\\") }}
	s := newSession(t, 30, 6, opt, false)
	ch := s.read(context.Background())
	s.typeWait("a\\\rb", ". b")
	s.tm.Type("\r")
	if r := s.result(ch); r.line != "a\\\nb" {
		t.Errorf("got %q", r.line)
	}
}

func TestEnds(t *testing.T) {
	s := newSession(t, 30, 6, nil, false)
	ch := s.read(context.Background())
	s.typeWait("abc", "> abc")
	s.tm.Type("\x03")
	if r := s.result(ch); !errors.Is(r.err, ErrInterrupted) {
		t.Errorf("Ctrl+C: %v", r.err)
	}
	s.tm.WaitText(wait, "> abc^C")

	ch = s.read(context.Background())
	time.Sleep(50 * time.Millisecond)
	s.tm.Type("\x04")
	if r := s.result(ch); r.err != io.EOF {
		t.Errorf("Ctrl+D: %v", r.err)
	}

	// A timeout, then a key typed later is not lost.
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if r := s.result(s.read(ctx)); !errors.Is(r.err, context.DeadlineExceeded) {
		t.Errorf("timeout: %v", r.err)
	}
	s.tm.Type("k")
	time.Sleep(50 * time.Millisecond)
	ch = s.read(context.Background())
	s.tm.WaitText(wait, "> k")
	s.tm.Type("\r")
	if r := s.result(ch); r.line != "k" {
		t.Errorf("after timeout: %q, %v", r.line, r.err)
	}

	// Close from another goroutine.
	ch = s.read(context.Background())
	time.Sleep(50 * time.Millisecond)
	s.e.Close()
	if r := s.result(ch); !errors.Is(r.err, ErrClosed) {
		t.Errorf("Close: %v", r.err)
	}
	if _, err := s.e.ReadLine(context.Background()); !errors.Is(err, ErrClosed) {
		t.Errorf("after Close: %v", err)
	}
}

func TestPlain(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	out, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	e, _ := New(&Options{In: r, Out: out, Prompt: "? ", MaxLine: 10})
	go func() {
		io.WriteString(w, "one\r\n"+strings.Repeat("x", 20)+"\ntwo\nlast")
		w.Close()
	}()
	ctx := context.Background()
	for _, want := range []result{{"one", nil}, {"", ErrTooLarge}, {"two", nil}, {"last", nil}, {"", io.EOF}} {
		l, err := e.ReadLine(ctx)
		if l != want.line || !errors.Is(err, want.err) {
			t.Errorf("got %q, %v; want %q, %v", l, err, want.line, want.err)
		}
	}
	b, _ := os.ReadFile(out.Name())
	if string(b) != strings.Repeat("? ", 5) {
		t.Errorf("prompts written: %q", b)
	}
}

func TestPlainCancel(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	e, _ := New(&Options{In: r, Out: w, Plain: true})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := e.ReadLine(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout: %v", err)
	}
	io.WriteString(w, "kept\n")
	if l, err := e.ReadLine(context.Background()); l != "kept" || err != nil {
		t.Errorf("after timeout: %q, %v", l, err)
	}
}
