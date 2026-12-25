//go:build darwin || (linux && (386 || amd64 || arm || arm64 || riscv64 || loong64 || s390x))

package term

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/sys/pty"
)

// helperEnv makes the test binary act as a child program on a pty
// instead of running the tests; see TestMain.
const helperEnv = "RADLIB_TERM_TEST_HELPER"

// wait bounds every wait in these tests, so a bug fails a test instead
// of hanging it.
const wait = 20 * time.Second

func TestMain(m *testing.M) {
	switch os.Getenv(helperEnv) {
	case "":
		os.Exit(m.Run())
	case "watch":
		// Report each size of the controlling terminal, as a program
		// that redraws on resize does.
		ch, err := WatchSize(context.Background(), os.Stdout)
		if err != nil {
			fmt.Println("error:", err)
			os.Exit(1)
		}
		for ws := range ch {
			fmt.Printf("size %dx%d\n", ws.Col, ws.Row)
		}
	}
}

// openPty opens a pty pair that is closed when the test ends. Tests use
// the terminal side tty as a program would use its terminal, and ptm as
// the terminal emulator.
func openPty(t *testing.T) (ptm *pty.Pty, tty *os.File) {
	t.Helper()
	ptm, tty, err := pty.Open()
	if err != nil {
		t.Skip("no pty:", err)
	}
	t.Cleanup(func() { ptm.Close(); tty.Close() })
	return ptm, tty
}

// readFor reads from f until want has arrived or the wait is over, and
// returns everything read.
func readFor(t *testing.T, f *os.File, want string) string {
	t.Helper()
	f.SetReadDeadline(time.Now().Add(wait))
	defer f.SetReadDeadline(time.Time{})
	var got []byte
	buf := make([]byte, 256)
	for !strings.Contains(string(got), want) {
		n, err := f.Read(buf)
		got = append(got, buf[:n]...)
		if err != nil {
			t.Fatalf("reading for %q: got %q, %v", want, got, err)
		}
	}
	return string(got)
}

// quiet checks that nothing arrives on f for a short while.
func quiet(t *testing.T, f *os.File, why string) {
	t.Helper()
	f.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
	defer f.SetReadDeadline(time.Time{})
	buf := make([]byte, 256)
	n, err := f.Read(buf)
	if n > 0 {
		t.Errorf("%s: got %q", why, buf[:n])
	}
	if err != nil && !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("%s: %v", why, err)
	}
}

func write(t *testing.T, f *os.File, s string) {
	t.Helper()
	if _, err := f.WriteString(s); err != nil {
		t.Fatal(err)
	}
}

func attrs(t *testing.T, f *os.File) State {
	t.Helper()
	s, err := GetState(f)
	if err != nil {
		t.Fatal(err)
	}
	return *s
}

func TestIsTerminal(t *testing.T) {
	ptm, tty := openPty(t)
	if !IsTerminal(tty) || !IsTerminal(ptm.File()) {
		t.Error("a pty is not a terminal")
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	file, err := os.CreateTemp(t.TempDir(), "term")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	closed, _, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	closed.Close()
	for name, f := range map[string]*os.File{"pipe": r, "file": file, "nil": nil, "closed": closed.File()} {
		if IsTerminal(f) {
			t.Errorf("%s is a terminal", name)
		}
	}
}

func TestNotTerminal(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	for _, f := range []*os.File{r, nil} {
		calls := map[string]error{}
		_, calls["GetState"] = GetState(f)
		_, calls["MakeRaw"] = MakeRaw(f)
		_, calls["MakeCbreak"] = MakeCbreak(f)
		_, calls["Size"] = Size(f)
		_, calls["ReadPassword"] = ReadPassword(f)
		_, calls["WatchSize"] = WatchSize(context.Background(), f)
		calls["EnableVT"] = EnableVT(f)
		calls["Restore"] = Restore(f, &State{})
		for name, err := range calls {
			if !errors.Is(err, ErrNotTerminal) {
				t.Errorf("%s(%v) = %v, want ErrNotTerminal", name, f, err)
			}
		}
	}
	if err := Restore(r, nil); err != nil {
		t.Errorf("Restore with a nil State: %v", err)
	}
}

func TestMakeRaw(t *testing.T) {
	ptm, tty := openPty(t)
	before := attrs(t, tty)
	old, err := MakeRaw(tty)
	if err != nil {
		t.Fatal(err)
	}
	if *old != before {
		t.Error("MakeRaw returned a State other than the mode before")
	}
	raw := attrs(t, tty).s.t
	if raw.Lflag&(tECHO|tICANON|tISIG|tIEXTEN) != 0 || raw.Iflag&(tICRNL|tIXON) != 0 || raw.Oflag&tOPOST != 0 || raw.Cflag&tCSIZE != tCS8 {
		t.Errorf("not raw: %+v", raw)
	}
	// Keys arrive at once and unchanged: no line, no CR to NL, Ctrl-C
	// and Ctrl-S as bytes, and no echo.
	write(t, ptm.File(), "a\x03\x13\r")
	if got := readFor(t, tty, "\r"); got != "a\x03\x13\r" {
		t.Errorf("raw input %q", got)
	}
	quiet(t, ptm.File(), "echo in raw mode")
	// Output is not processed: "\n" stays "\n".
	write(t, tty, "x\n")
	if got := readFor(t, ptm.File(), "\n"); got != "x\n" {
		t.Errorf("raw output %q", got)
	}

	if err := Restore(tty, old); err != nil {
		t.Fatal(err)
	}
	if attrs(t, tty) != before {
		t.Error("Restore did not put the mode back")
	}
	write(t, ptm.File(), "hi\r")
	if got := readFor(t, ptm.File(), "hi\r\n"); got != "hi\r\n" {
		t.Errorf("echo after Restore: %q", got)
	}
	if got := readFor(t, tty, "\n"); got != "hi\n" {
		t.Errorf("line after Restore: %q", got)
	}
}

func TestMakeCbreak(t *testing.T) {
	ptm, tty := openPty(t)
	old, err := MakeCbreak(tty)
	if err != nil {
		t.Fatal(err)
	}
	defer Restore(tty, old)
	cb := attrs(t, tty).s.t
	if cb.Lflag&(tECHO|tICANON) != 0 || cb.Lflag&tISIG == 0 || cb.Oflag&tOPOST == 0 || cb.Iflag&tICRNL == 0 {
		t.Errorf("not cbreak: %+v", cb)
	}
	write(t, ptm.File(), "a")
	if got := readFor(t, tty, "a"); got != "a" {
		t.Errorf("cbreak input %q", got)
	}
	write(t, ptm.File(), "\r")
	if got := readFor(t, tty, "\n"); got != "\n" {
		t.Errorf("Enter in cbreak mode: %q", got)
	}
	quiet(t, ptm.File(), "echo in cbreak mode")
	write(t, tty, "x\n")
	if got := readFor(t, ptm.File(), "\r\n"); got != "x\r\n" {
		t.Errorf("cbreak output %q", got)
	}
}

// readPassword runs ReadPassword on tty and types input on ptm once echo
// is off and line input on, as a person would after the prompt.
func readPassword(t *testing.T, ptm *pty.Pty, tty *os.File, input string) ([]byte, error) {
	t.Helper()
	type result struct {
		b   []byte
		err error
	}
	done := make(chan result, 1)
	go func() {
		b, err := ReadPassword(tty)
		done <- result{b, err}
	}()
	end := time.Now().Add(wait)
	for l := attrs(t, tty).s.t.Lflag; l&tECHO != 0 || l&tICANON == 0; l = attrs(t, tty).s.t.Lflag {
		if time.Now().After(end) {
			t.Fatal("password mode never set")
		}
		time.Sleep(time.Millisecond)
	}
	write(t, ptm.File(), input)
	select {
	case r := <-done:
		return r.b, r.err
	case <-time.After(wait):
		t.Fatal("ReadPassword did not return")
	}
	return nil, nil
}

func TestReadPassword(t *testing.T) {
	ptm, tty := openPty(t)
	before := attrs(t, tty)
	for _, c := range []struct{ in, want string }{
		{"s3cret\r", "s3cret"},
		{"two words\n", "two words"},
		{"typo\x7f\x7f\x7f\x7fright\r", "right"}, // the line discipline's erase works
		{"\r", ""},
	} {
		b, err := readPassword(t, ptm, tty, c.in)
		if err != nil || string(b) != c.want {
			t.Errorf("typing %q: got %q, %v; want %q", c.in, b, err, c.want)
		}
		quiet(t, ptm.File(), "echo of a password")
		if attrs(t, tty) != before {
			t.Errorf("typing %q: mode not restored", c.in)
		}
	}
	// Ctrl-D at the start of a line is the end of input.
	if b, err := readPassword(t, ptm, tty, "\x04"); err != io.EOF || b != nil {
		t.Errorf("Ctrl-D: %q, %v; want io.EOF", b, err)
	}
	// Ctrl-D after text ends the line without a newline, and a second
	// one the input.
	if b, err := readPassword(t, ptm, tty, "abc\x04\x04"); err != nil || string(b) != "abc" {
		t.Errorf("abc Ctrl-D Ctrl-D: %q, %v", b, err)
	}
	if attrs(t, tty) != before {
		t.Error("mode not restored")
	}
}

// ReadPassword works from raw mode too, as in a full-screen program that
// asks for a password: it turns line input and CR-to-NL on for the line,
// then puts raw mode back.
func TestReadPasswordFromRaw(t *testing.T) {
	ptm, tty := openPty(t)
	orig, err := MakeRaw(tty)
	if err != nil {
		t.Fatal(err)
	}
	defer Restore(tty, orig)
	raw := attrs(t, tty)
	for _, c := range []struct{ in, want string }{
		{"s3cret\r", "s3cret"},
		{"typo\x7f\x7f\x7f\x7fright\r", "right"},
	} {
		b, err := readPassword(t, ptm, tty, c.in)
		if err != nil || string(b) != c.want {
			t.Errorf("typing %q: got %q, %v; want %q", c.in, b, err, c.want)
		}
		quiet(t, ptm.File(), "echo of a password")
		if attrs(t, tty) != raw {
			t.Errorf("typing %q: raw mode not restored", c.in)
		}
	}
}

func TestSize(t *testing.T) {
	ptm, tty := openPty(t)
	want := Winsize{Row: 30, Col: 100, Xpixel: 800, Ypixel: 600}
	if err := ptm.SetSize(want); err != nil {
		t.Fatal(err)
	}
	for _, f := range []*os.File{tty, ptm.File()} {
		got, err := Size(f)
		if err != nil || got != want {
			t.Errorf("Size = %+v, %v; want %+v", got, err, want)
		}
	}
	if err := EnableVT(tty); err != nil {
		t.Errorf("EnableVT on a pty: %v", err)
	}
}

// WatchSize in a child whose controlling terminal is the pty sees each
// resize: the kernel sends it SIGWINCH when the size changes.
func TestWatchSizeSignal(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c := exec.Command(exe, "-test.run=^$")
	c.Env = append(os.Environ(), helperEnv+"=watch")
	ptm, err := pty.Start(c, &pty.Options{Size: Winsize{Col: 80, Row: 24}})
	if err != nil {
		t.Skip("no pty:", err)
	}
	defer func() {
		c.Process.Kill()
		ptm.Close()
		c.Wait()
	}()
	r := bufio.NewReader(ptm)
	ptm.File().SetReadDeadline(time.Now().Add(wait))
	expect := func(want string) {
		t.Helper()
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				t.Fatalf("waiting for %q: %v", want, err)
			}
			line = strings.TrimSpace(line)
			if line == want {
				return
			}
			if strings.HasPrefix(line, "error") {
				t.Fatal(line)
			}
		}
	}
	expect("size 80x24")
	for _, ws := range []Winsize{{Col: 120, Row: 40}, {Col: 60, Row: 20}} {
		if err := ptm.SetSize(ws); err != nil {
			t.Fatal(err)
		}
		expect(fmt.Sprintf("size %dx%d", ws.Col, ws.Row))
	}
}

func TestWatchSizeCancel(t *testing.T) {
	_, tty := openPty(t)
	ctx, cancel := context.WithCancel(context.Background())
	ch, err := WatchSize(ctx, tty)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := <-ch; !ok {
		t.Fatal("no first size")
	}
	cancel()
	select {
	case _, ok := <-ch:
		if ok {
			t.Error("a size after cancel without a resize")
		}
	case <-time.After(wait):
		t.Fatal("channel not closed after cancel")
	}
}

// resize sets tty's size from ptm and sends this process SIGWINCH, as the
// kernel would if tty were its controlling terminal, then gives
// WatchSize's goroutine time to take it.
func resize(t *testing.T, ptm *pty.Pty, ws Winsize) {
	t.Helper()
	if err := ptm.SetSize(ws); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGWINCH); err != nil {
		t.Fatal(err)
	}
	time.Sleep(testutil.Scale(200 * time.Millisecond))
}

// A receiver that does not keep up sees only the latest size: the sizes
// it has not taken, the first one included, are replaced, not queued.
func TestWatchSizeLatestWins(t *testing.T) {
	ptm, tty := openPty(t)
	first := Winsize{Col: 80, Row: 24}
	if err := ptm.SetSize(first); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := WatchSize(ctx, tty)
	if err != nil {
		t.Fatal(err)
	}
	last := Winsize{Col: 60, Row: 20}
	resize(t, ptm, Winsize{Col: 120, Row: 40})
	resize(t, ptm, last)
	select {
	case ws := <-ch:
		if ws != last {
			t.Errorf("got %+v, want the latest %+v", ws, last)
		}
	case <-time.After(wait):
		t.Fatal("no size")
	}
	select {
	case ws := <-ch:
		t.Errorf("backlog: %+v after the latest size", ws)
	default:
	}
}

// Cancel closes the channel even when nobody has read from it, including
// after a resize the receiver never took.
func TestWatchSizeCancelNoReader(t *testing.T) {
	ptm, tty := openPty(t)
	if err := ptm.SetSize(Winsize{Col: 80, Row: 24}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ch, err := WatchSize(ctx, tty)
	if err != nil {
		t.Fatal(err)
	}
	last := Winsize{Col: 100, Row: 30}
	resize(t, ptm, last)
	cancel()
	end := time.After(wait)
	var got []Winsize
	for {
		select {
		case ws, ok := <-ch:
			if !ok {
				if len(got) > 1 || len(got) == 1 && got[0] != last {
					t.Errorf("after cancel got %+v, want at most %+v", got, last)
				}
				return
			}
			got = append(got, ws)
		case <-end:
			t.Fatal("channel not closed after cancel")
		}
	}
}
