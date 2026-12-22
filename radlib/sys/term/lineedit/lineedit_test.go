//go:build linux || darwin

package lineedit

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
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
	// The screen reflows and tells its size at once, whatever terminal
	// the tests run in (see live.New).
	t.Setenv("XTERM_VERSION", "")
	t.Setenv("TMUX", "")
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

// waitCursor waits until the cursor is at x, y (y < 0: any row).
func (s *session) waitCursor(x, y int) {
	s.t.Helper()
	s.tm.WaitFor(wait, fmt.Sprintf("cursor at %d,%d", x, y), func([]string) bool {
		cx, cy := s.tm.Cursor()
		return cx == x && (y < 0 || cy == y)
	})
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
	s.waitCursor(0, 1)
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
	// off: the terminal supports 2027 but has it off, so the editor
	// turns it on while reading.
	for _, c := range []struct{ drop, off bool }{{false, false}, {true, false}, {false, true}} {
		drop := c.drop
		s := newSession(t, 40, 6, nil, drop)
		if c.off {
			s.tm.TTY.WriteString("\x1b[?2027l")
		}
		ch := s.read(context.Background())
		s.tm.WaitText(wait, ">")
		family := "\U0001F468\u200D\U0001F469\u200D\U0001F467"
		s.tm.Type("a" + family + "b")
		s.tm.WaitText(wait, "b")
		want := 2 + 1 + 2 + 1 // prompt, a, family as one cluster, b
		if drop {
			want = 2 + 1 + 6 + 1 // without mode 2027: per code point
		}
		s.waitCursor(want, -1)
		s.tm.Type("\x1b[D\x1b[D\x7f\r")
		if r := s.result(ch); r.line != family+"b" {
			t.Errorf("drop=%v: Left steps by cluster: got %q", drop, r.line)
		}
		// The second ReadLine uses the same model (and turns 2027 on again).
		ch = s.read(context.Background())
		s.tm.Type(family + "c")
		s.tm.WaitText(wait, "c")
		s.waitCursor(want-1, -1)
		s.tm.Type("\r")
		s.result(ch)
		if n := strings.Count(string(s.tm.Raw()), "\x1b[?2027h"); c.off && n != 2 {
			t.Errorf("mode 2027 turned on %d times, want 2", n)
		}
	}
}

// TestQueryCutShort checks that a width model query cut short by ctx is
// asked again by the next ReadLine: it was marked done before the wait,
// so the editor kept counting per code point on a terminal that
// clusters graphemes.
func TestQueryCutShort(t *testing.T) {
	s := newSession(t, 40, 6, nil, false)
	s.tm.DropReplies(func([]byte) bool { return true })
	ctx, cancel := context.WithCancel(context.Background())
	ch := s.read(ctx)
	s.tm.WaitFor(wait, "query sent", func([]string) bool { return strings.Contains(string(s.tm.Raw()), "\x1b[c") })
	cancel()
	if r := s.result(ch); !errors.Is(r.err, context.Canceled) {
		t.Fatalf("first ReadLine: %q, %v", r.line, r.err)
	}
	s.tm.DropReplies(nil)
	ch = s.read(context.Background())
	s.tm.WaitText(wait, ">")
	family := "\U0001F468\u200D\U0001F469\u200D\U0001F467"
	s.tm.Type("a" + family + "b")
	s.tm.WaitText(wait, "b")
	s.waitCursor(2+1+2+1, -1) // prompt, a, family as one cluster, b
	s.tm.Type("\r")
	if r := s.result(ch); r.line != "a"+family+"b" {
		t.Errorf("second ReadLine: %q, %v", r.line, r.err)
	}
}

// TestQueryLateDA checks a query cut short between the terminal's mode
// 2027 answer and its DA1 answer: the DA1 that comes late, during the
// next ReadLine's query, must not stand for the answers it has lost.
func TestQueryLateDA(t *testing.T) {
	s := newSession(t, 40, 6, nil, false)
	da := make(chan []byte, 1)
	s.tm.DropReplies(func(b []byte) bool {
		if strings.HasSuffix(string(b), "c") {
			da <- append([]byte(nil), b...)
			return true
		}
		return false
	})
	ctx, cancel := context.WithCancel(context.Background())
	ch := s.read(ctx)
	var late []byte
	select {
	case late = <-da:
	case <-time.After(wait):
		t.Fatal("no DA1 query")
	}
	time.Sleep(50 * time.Millisecond) // the 2027 answer is read
	cancel()
	if r := s.result(ch); !errors.Is(r.err, context.Canceled) {
		t.Fatalf("first ReadLine: %q, %v", r.line, r.err)
	}
	// The second query's 2027 answer is lost; the first one's DA1 comes
	// before the second one's.
	s.tm.DropReplies(func(b []byte) bool { return strings.HasSuffix(string(b), "$y") })
	if _, err := s.tm.PTM.Write(late); err != nil {
		t.Fatal(err)
	}
	ch = s.read(context.Background())
	s.tm.WaitText(wait, ">")
	family := "\U0001F468\u200D\U0001F469\u200D\U0001F467"
	s.tm.Type("a" + family + "b")
	s.tm.WaitText(wait, "b")
	s.waitCursor(2+1+2+1, -1) // prompt, a, family as one cluster, b
	s.tm.Type("\r")
	s.result(ch)
}

func TestWrapAndResize(t *testing.T) {
	s := newSession(t, 20, 8, nil, false)
	ch := s.read(context.Background())
	s.tm.WaitText(wait, ">")
	text := strings.Repeat("0123456789", 4)
	s.tm.Type(text)
	s.tm.WaitFor(wait, "the text typed", func(l []string) bool { return l[2] == "89" })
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

// TestWriterPartialLine checks that Writer holds text without a line
// break until its break, or until ReadLine ends, as progress does.
func TestWriterPartialLine(t *testing.T) {
	s := newSession(t, 30, 6, nil, false)
	ch := s.read(context.Background())
	s.typeWait("abc", "> abc")
	w := s.e.Writer()
	fmt.Fprint(w, "part one, ")
	fmt.Fprint(w, "part two\n")
	fmt.Fprint(w, "tail")
	s.tm.WaitText(wait, "part two")
	s.tm.Type("\r")
	if r := s.result(ch); r.line != "abc" {
		t.Errorf("got %q", r.line)
	}
	s.tm.WaitText(wait, "tail")
	l := s.tm.Lines()
	if l[0] != "part one, part two" || l[1] != "> abc" || l[2] != "tail" {
		t.Errorf("screen:\n%s", strings.Join(l, "\n"))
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

// TestNeedMoreUsesEditor checks that NeedMore may use Writer and
// SetPrompt: it once ran with the editor's lock held, and deadlocked.
func TestNeedMoreUsesEditor(t *testing.T) {
	var e *Editor
	opt := &Options{Prompt: "> ", ContinuationPrompt: ". ", NeedMore: func(s string) bool {
		fmt.Fprintf(e.Writer(), "checking %q\n", s)
		more := strings.HasSuffix(s, "\\")
		if more {
			e.SetPrompt(">> ")
		}
		return more
	}}
	s := newSession(t, 40, 8, opt, false)
	e = s.e
	ch := s.read(context.Background())
	s.typeWait("a\\\r", `checking "a\\"`)
	s.typeWait("b", ". b")
	s.tm.WaitText(wait, ">> a")
	s.tm.Type("\r")
	if r := s.result(ch); r.line != "a\\\nb" {
		t.Errorf("got %q", r.line)
	}
}

func TestTypeAhead(t *testing.T) {
	s := newSession(t, 30, 6, nil, false)
	ch := s.read(context.Background())
	s.tm.WaitText(wait, ">")
	s.tm.Type("ls\rpwd\r\x1b[")
	if r := s.result(ch); r.line != "ls" {
		t.Fatalf("first: %q, %v", r.line, r.err)
	}
	ch = s.read(context.Background())
	if r := s.result(ch); r.line != "pwd" {
		t.Fatalf("second: %q, %v", r.line, r.err)
	}
	// The partial sequence held by the decoder ends as Left.
	ch = s.read(context.Background())
	s.tm.Type("Dx")
	s.tm.WaitText(wait, "> x")
	s.tm.Type("\x1b[Dy\r")
	if r := s.result(ch); r.line != "yx" {
		t.Errorf("third: %q, %v", r.line, r.err)
	}
}

func TestInterruptDropsTypeAhead(t *testing.T) {
	s := newSession(t, 30, 6, nil, false)
	ch := s.read(context.Background())
	s.tm.WaitText(wait, ">")
	s.tm.Type("abc\x03y\r")
	if r := s.result(ch); !errors.Is(r.err, ErrInterrupted) {
		t.Fatalf("Ctrl+C: %q, %v", r.line, r.err)
	}
	ch = s.read(context.Background())
	time.Sleep(50 * time.Millisecond)
	s.tm.Type("z\r")
	if r := s.result(ch); r.line != "z" {
		t.Errorf("after Ctrl+C: %q, %v", r.line, r.err)
	}
}

func TestStalePaste(t *testing.T) {
	s := newSession(t, 30, 6, nil, false)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	ch := s.read(ctx)
	s.tm.WaitText(wait, ">")
	s.tm.Type("\x1b[200~par")
	if r := s.result(ch); !errors.Is(r.err, context.DeadlineExceeded) {
		t.Fatalf("timeout: %v", r.err)
	}
	// The end marker never comes: the paste ends after pasteWait.
	ch = s.read(context.Background())
	s.tm.WaitText(wait, "> par")
	s.tm.Type("x\r")
	if r := s.result(ch); r.line != "parx" {
		t.Errorf("got %q, %v", r.line, r.err)
	}
}

func TestWriterDuringQuery(t *testing.T) {
	s := newSession(t, 30, 8, nil, false)
	// No DA1 answer: the first ReadLine waits queryWait for it.
	s.tm.DropReplies(func(b []byte) bool { return strings.HasSuffix(string(b), "c") })
	ch := s.read(context.Background())
	time.Sleep(50 * time.Millisecond)
	fmt.Fprintf(s.e.Writer(), "log a\nlog b\n")
	s.tm.WaitText(wait, ">")
	l := s.tm.Lines()
	if l[0] != "log a" || l[1] != "log b" {
		t.Errorf("screen:\n%s", strings.Join(l, "\n"))
	}
	s.tm.Type("\r")
	s.result(ch)
}

func TestReadLimitedBoundary(t *testing.T) {
	// The input ends exactly at a buffer-full boundary, with no line break.
	r := bufio.NewReaderSize(strings.NewReader(strings.Repeat("a", 32)), 16)
	if _, err, next := readLimited(r, 10); err != ErrTooLarge || next != io.EOF {
		t.Errorf("got %v, %v; want ErrTooLarge, io.EOF", err, next)
	}
	r = bufio.NewReader(strings.NewReader("abc"))
	if s, err, next := readLimited(r, 10); s != "abc" || err != nil || next != io.EOF {
		t.Errorf("last line: %q, %v, %v", s, err, next)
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
	h := NewHistory(nil)
	e, _ := New(&Options{In: r, Out: out, Prompt: "? ", MaxLine: 10, History: h})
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
	if got := h.Entries(); len(got) != 0 {
		t.Errorf("piped lines in the history: %q", got)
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

// dragWindow changes the terminal's size in many small steps, as
// dragging a window's corner does, and ends at cols by rows.
func (s *session) dragWindow(seed uint64, w, h, cols, rows int) {
	rng := rand.New(rand.NewPCG(seed, 105))
	for range 6 {
		dw, dh := rng.IntN(9)-4, rng.IntN(5)-2
		for range 12 {
			w = min(max(w+dw+rng.IntN(3)-1, 24), 90)
			h = min(max(h+dh+rng.IntN(3)-1, 14), 30)
			s.tm.Resize(w, h)
			// The pty is not this process's controlling terminal, so
			// send the resize signal by hand.
			syscall.Kill(os.Getpid(), syscall.SIGWINCH)
			time.Sleep(time.Millisecond) // lets the editor hear some of the sizes
		}
	}
	s.tm.Resize(cols, rows)
	syscall.Kill(os.Getpid(), syscall.SIGWINCH)
}

// A window dragged about while text is typed at the prompt keeps one
// prompt, with the output above it and no blank rows (#105).
func TestResizeDrag(t *testing.T) {
	for seed := range uint64(4) {
		s := newSession(t, 60, 24, &Options{Prompt: "db> "}, false)
		ch := s.read(context.Background())
		s.tm.WaitText(wait, "db>")
		fmt.Fprintln(s.e.Writer(), "out 1\nout 2\nout 3")
		s.tm.WaitText(wait, "out 3")
		text := strings.Repeat("0123456789", 10)
		s.tm.Type(text)
		s.tm.WaitFor(wait, "the text typed", func(l []string) bool { return l[4] == text[56:] })
		const cols = 44
		want := []string{"out 1", "out 2", "out 3",
			"db> " + text[:40], text[40:84], text[84:]}
		check := func(what string, want []string) {
			t.Helper()
			s.tm.WaitFor(wait, what, func(l []string) bool {
				for i, row := range l {
					if i < len(want) && row != want[i] || i >= len(want) && row != "" {
						return false
					}
				}
				return true
			})
		}
		s.dragWindow(seed, 60, 24, cols, 20)
		check("one prompt after the drag", want)
		// The cursor comes back to the end of the text when the size
		// has settled.
		s.waitCursor(16, 5)
		// A key right after the next drag, before the size has settled.
		s.dragWindow(seed+100, cols, 20, cols, 22)
		s.tm.Type("!")
		want[5] += "!"
		check("one prompt after a drag and a key", want)
		s.waitCursor(17, 5)
		s.tm.Type("\r")
		if r := s.result(ch); r.line != text+"!" {
			t.Errorf("got %q", r.line)
		}
		check("the line after Enter", want)
		s.e.Close()
	}
}
