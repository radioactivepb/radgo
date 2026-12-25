package zzwincheck

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/pty"
	"git.radon.win/radon/radgo/radlib/text/vt"
)

var vtSequence = regexp.MustCompile("\x1b\\[[0-?]*[ -/]*[@-~]|\x1b\\][^\x07\x1b]*(\x07|\x1b\\\\)|\x1b.")

// ptyReader reads a Pty all the time, as a terminal does, and keeps the
// output raw and as a screen shows it.
type ptyReader struct {
	mu   sync.Mutex
	raw  []byte
	scr  *vt.Screen
	err  error
	done chan struct{} // closed once Read has failed
}

func readPty(p *pty.Pty, cols, rows int) *ptyReader {
	// Queries are answered, as by a terminal: a console may wait for that.
	scr := vt.NewScreen(cols, rows, &vt.Options{OnReply: func(b []byte) { p.Write(b) }})
	r := &ptyReader{scr: scr, done: make(chan struct{})}
	go func() {
		defer close(r.done)
		b := make([]byte, 4096)
		for {
			n, err := p.Read(b)
			r.mu.Lock()
			r.raw = append(r.raw, b[:n]...)
			r.scr.Write(b[:n])
			r.err = err
			r.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	return r
}

func (r *ptyReader) has(s string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Contains(vtSequence.ReplaceAllString(string(r.raw), ""), s) ||
		strings.Contains(r.scr.MainText(0), s)
}

// tail is the end of the output, for the report.
func (r *ptyReader) tail() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := vtSequence.ReplaceAllString(string(r.raw), "")
	if len(s) > 800 {
		s = s[len(s)-800:]
	}
	return redact(s)
}

// wait waits until the output holds s.
func (r *ptyReader) wait(s string, d time.Duration) bool {
	end := time.Now().Add(d)
	for {
		if r.has(s) {
			return true
		}
		select {
		case <-r.done:
			return r.has(s)
		case <-time.After(20 * time.Millisecond):
		}
		if time.Now().After(end) {
			return false
		}
	}
}

func (r *ptyReader) readError() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.err
}

// expect fails the test unless s shows up.
func (r *ptyReader) expect(t *testing.T, what, s string, d time.Duration) {
	t.Helper()
	start := time.Now()
	if !r.wait(s, d) {
		t.Fatalf("%s: %q not in the output after %v; read error %s; output ends %q", what, s, d, errText(r.readError()), r.tail())
	}
	t.Logf("%s: got %q after %v", what, s, time.Since(start).Round(time.Millisecond))
}

func typeInto(t *testing.T, p *pty.Pty, s string) {
	t.Helper()
	within(t, 10*time.Second, "Write", func() {
		if n, err := io.WriteString(p, s); err != nil || n != len(s) {
			t.Errorf("Write %q = %d, %s", s, n, errText(err))
		}
	})
}

// waitExit waits for c, which the caller started.
func waitExit(t *testing.T, c *exec.Cmd, d time.Duration) error {
	t.Helper()
	var err error
	within(t, d, "cmd.Wait", func() { err = c.Wait() })
	return err
}

func startShell(t *testing.T, opt *pty.Options, name string, args ...string) (*exec.Cmd, *pty.Pty) {
	t.Helper()
	c := exec.Command(name, args...)
	c.Dir = os.TempDir() // the one the parent process made and removes
	var p *pty.Pty
	var err error
	within(t, 30*time.Second, "pty.Start", func() { p, err = pty.Start(c, opt) })
	if err != nil {
		t.Fatalf("pty.Start(%s): %s", name, errText(err))
	}
	t.Logf("pty.Start(%s): ok, pid %d", name, c.Process.Pid)
	return c, p
}

// ptyShell reads output, answers typed input, resizes, and exits.
type ptyShell struct {
	name  string
	args  []string
	ready func(t *testing.T, p *pty.Pty, r *ptyReader)
	echo  string // a command whose output, not whose text, holds "marker123"
	ask   string // a command that prints "askme" and reads a line
	reply string // a command that prints got=answer42;
	size  func(tag string) string
}

func (s ptyShell) run(t *testing.T) {
	c, p := startShell(t, &pty.Options{Size: pty.Winsize{Col: 100, Row: 30}}, s.name, s.args...)
	defer func() {
		c.Process.Kill()
		p.Close()
	}()
	r := readPty(p, 100, 30)
	ws, err := p.Size()
	t.Logf("Size after Start: %dx%d, err %s", ws.Col, ws.Row, errText(err))
	if ws.Col != 100 || ws.Row != 30 {
		t.Errorf("Size = %dx%d, want 100x30", ws.Col, ws.Row)
	}
	if s.ready != nil {
		s.ready(t, p, r)
	}

	typeInto(t, p, s.echo+"\r")
	r.expect(t, "output of a command", "marker123", 60*time.Second)
	typeInto(t, p, s.ask+"\r")
	r.expect(t, "the program's question", "askme", 30*time.Second)
	typeInto(t, p, "answer42\r")
	typeInto(t, p, s.reply+"\r")
	r.expect(t, "typed input answered", "got=answer42;", 30*time.Second)

	typeInto(t, p, s.size("size1=")+"\r")
	r.expect(t, "size the program sees", "size1=100x30;", 60*time.Second)

	if err := p.SetSize(pty.Winsize{Col: 120, Row: 40}); err != nil {
		t.Fatalf("SetSize(120x40): %s", errText(err))
	}
	ws, err = p.Size()
	t.Logf("Size after SetSize: %dx%d, err %s", ws.Col, ws.Row, errText(err))
	if ws.Col != 120 || ws.Row != 40 {
		t.Errorf("Size = %dx%d, want 120x40", ws.Col, ws.Row)
	}
	r.mu.Lock()
	r.scr.Resize(120, 40)
	r.mu.Unlock()
	time.Sleep(time.Second)
	typeInto(t, p, s.size("size2=")+"\r")
	r.expect(t, "new size the program sees", "size2=120x40;", 60*time.Second)

	typeInto(t, p, "exit 7\r")
	select {
	case <-r.done:
	case <-time.After(30 * time.Second):
		t.Fatalf("no end of output 30 s after exit; output ends %q", r.tail())
	}
	t.Logf("read after exit: %s (io.EOF exactly: %v)", errText(r.readError()), r.readError() == io.EOF)
	if r.readError() != io.EOF {
		t.Errorf("read after exit = %s, want io.EOF", errText(r.readError()))
	}
	err = waitExit(t, c, 30*time.Second)
	code := c.ProcessState.ExitCode()
	t.Logf("Wait: %s, exit code %d", errText(err), code)
	if code != 7 {
		t.Errorf("exit code %d, want 7", code)
	}
}

func TestPtyCmdExe(t *testing.T) {
	isolated(t, 4*time.Minute, func(t *testing.T) {
		ptyShell{
			name: "cmd.exe", args: []string{"/d", "/q", "/k"},
			echo:  "echo mark^er123",
			ask:   "set /p zz=as^kme:",
			reply: "echo got=%zz%;",
			size: func(tag string) string {
				return `powershell -NoLogo -NoProfile -Command "'` + tag + `'+[Console]::WindowWidth+'x'+[Console]::WindowHeight+';'"`
			},
		}.run(t)
	})
}

// psInit keeps what is typed out of the user's PowerShell history file.
const psInit = "try { Set-PSReadLineOption -HistorySaveStyle SaveNothing -ErrorAction Stop } " +
	"catch { Remove-Module PSReadLine -Force -ErrorAction SilentlyContinue }"

func TestPtyPowerShell(t *testing.T) {
	isolated(t, 4*time.Minute, func(t *testing.T) {
		ptyShell{
			name: "powershell.exe", args: []string{"-NoLogo", "-NoProfile", "-NoExit", "-Command", psInit},
			ready: func(t *testing.T, p *pty.Pty, r *ptyReader) {
				r.expect(t, "prompt", "PS ", 60*time.Second)
				time.Sleep(time.Second)
			},
			echo:  "Write-Output ('mar'+'ker123')",
			ask:   "$zz = Read-Host ('as'+'kme')",
			reply: `Write-Output "got=$zz;"`,
			size: func(tag string) string {
				return "Write-Output ('" + tag + "'+[Console]::WindowWidth+'x'+[Console]::WindowHeight+';')"
			},
		}.run(t)
	})
}

// TestPtyCloseWhileRunning: Close returns, ends a program that is still
// running (cmd.exe /k, which may ignore CTRL_CLOSE_EVENT, so up to 5 s
// later), and Read then matches os.ErrClosed, the waiting one too.
func TestPtyCloseWhileRunning(t *testing.T) {
	isolated(t, 90*time.Second, func(t *testing.T) {
		c, p := startShell(t, nil, "cmd.exe", "/d", "/q", "/k")
		defer c.Process.Kill()
		r := readPty(p, 80, 24)
		typeInto(t, p, "echo al^ive\r")
		r.expect(t, "program running", "alive", 30*time.Second)
		time.Sleep(time.Second) // so that a Read is waiting

		start := time.Now()
		var err error
		within(t, 10*time.Second, "Close", func() { err = p.Close() })
		t.Logf("Close returned %s after %v", errText(err), time.Since(start).Round(time.Millisecond))
		if err != nil {
			t.Errorf("Close: %s", errText(err))
		}
		select {
		case <-r.done:
			t.Logf("waiting Read returned %s (os.ErrClosed: %v)", errText(r.readError()), errors.Is(r.readError(), os.ErrClosed))
			if !errors.Is(r.readError(), os.ErrClosed) {
				t.Errorf("the waiting Read returned %s, want os.ErrClosed", errText(r.readError()))
			}
		case <-time.After(10 * time.Second):
			t.Error("the waiting Read did not return after Close")
		}
		n, err := p.Read(make([]byte, 16))
		t.Logf("Read after Close: %d, %s", n, errText(err))
		if !errors.Is(err, os.ErrClosed) {
			t.Errorf("Read after Close = %s, want os.ErrClosed", errText(err))
		}
		err = waitExit(t, c, 20*time.Second)
		t.Logf("program ended %v after Close: %s, exit code %d", time.Since(start).Round(time.Millisecond), errText(err), c.ProcessState.ExitCode())
		_, err = p.Size()
		t.Logf("Size after Close: %s (os.ErrClosed: %v, os.ErrInvalid: %v)", errText(err), errors.Is(err, os.ErrClosed), errors.Is(err, os.ErrInvalid))
	})
}

// TestPtyEmptyWrite looks into review finding pty-breaks-6: by reading,
// Write(nil) ends the pseudo console and the program is killed 5 s later.
// The test fails if that happens.
func TestPtyEmptyWrite(t *testing.T) {
	isolated(t, 90*time.Second, func(t *testing.T) {
		c, p := startShell(t, nil, "cmd.exe", "/d", "/q", "/k")
		exited := make(chan error, 1)
		go func() { exited <- c.Wait() }()
		defer func() {
			c.Process.Kill()
			p.Close()
		}()
		r := readPty(p, 80, 24)
		typeInto(t, p, "echo be^fore\r")
		r.expect(t, "program running", "before", 30*time.Second)

		var n int
		var err error
		within(t, 10*time.Second, "Write(nil)", func() { n, err = p.Write(nil) })
		t.Logf("Write(nil) = %d, %s; waiting 7 s", n, errText(err))
		time.Sleep(7 * time.Second)

		ws, serr := p.Size()
		t.Logf("after 7 s: Size %dx%d, err %s", ws.Col, ws.Row, errText(serr))
		select {
		case werr := <-exited:
			t.Fatalf("CONFIRMED pty-breaks-6: the program ended after Write(nil): %s, exit code %d; read error %s", errText(werr), c.ProcessState.ExitCode(), errText(r.readError()))
		default:
		}
		n, err = p.Write([]byte("echo st^ill\r"))
		t.Logf("next Write = %d, %s", n, errText(err))
		if err != nil || !r.wait("still", 20*time.Second) {
			t.Fatalf("CONFIRMED pty-breaks-6 (or worse): no answer after Write(nil); read error %s", errText(r.readError()))
		}
		t.Log("NOT confirmed: the program still answers after Write(nil)")
	})
}
