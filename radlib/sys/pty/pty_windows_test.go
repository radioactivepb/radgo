//go:build windows && go1.25

package pty

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

// conptyDeadline bounds how long a test waits for its child; past it
// the controller is closed, which ends the child, and the test fails.
const conptyDeadline = 30 * time.Second

// conptyStart starts c on a pseudo console, skipping the test when the
// system has none (Windows before 10 1809).
func conptyStart(t *testing.T, c *exec.Cmd, opt *Options) *Pty {
	t.Helper()
	ptm, err := Start(c, opt)
	if errors.Is(err, ErrUnsupported) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	return ptm
}

// conptyReadAll reads ptm until it ends, closing it at the deadline.
func conptyReadAll(t *testing.T, ptm *Pty) string {
	t.Helper()
	timer := time.AfterFunc(conptyDeadline, func() { ptm.Close() })
	defer timer.Stop()
	var buf bytes.Buffer
	_, err := io.Copy(&buf, ptm)
	if err != nil && !errors.Is(err, os.ErrClosed) {
		t.Errorf("read: %v", err)
	}
	if !timer.Stop() {
		t.Fatalf("output did not end within %v; got %q", conptyDeadline, buf.String())
	}
	if n, err := ptm.Read(make([]byte, 8)); n != 0 || err != io.EOF {
		t.Errorf("Read at the end = %d, %v; want 0, io.EOF", n, err)
	}
	return buf.String()
}

func conptyCmdExe(t *testing.T) string {
	p, err := exec.LookPath("cmd.exe")
	if err != nil {
		t.Skip(err)
	}
	return p
}

func TestConPTYStart(t *testing.T) {
	c := exec.Command(conptyCmdExe(t), "/c", "echo conpty-hello")
	ptm := conptyStart(t, c, &Options{Size: Winsize{Col: 100, Row: 30}})
	defer ptm.Close()
	out := conptyReadAll(t, ptm)
	if err := c.Wait(); err != nil {
		t.Errorf("Wait: %v", err)
	}
	if !strings.Contains(out, "conpty-hello") {
		t.Errorf("output %q lacks conpty-hello", out)
	}
}

func TestConPTYSize(t *testing.T) {
	c := exec.Command(conptyCmdExe(t), "/q", "/k")
	ptm := conptyStart(t, c, &Options{Size: Winsize{Col: 100, Row: 30}})
	defer ptm.Close()
	if ws, err := ptm.Size(); err != nil || ws.Col != 100 || ws.Row != 30 {
		t.Fatalf("Size = %+v, %v; want 100x30", ws, err)
	}
	if err := ptm.SetSize(Winsize{Col: 120, Row: 40}); err != nil {
		t.Fatal(err)
	}
	if ws, err := ptm.Size(); err != nil || ws.Col != 120 || ws.Row != 40 {
		t.Fatalf("Size = %+v, %v; want 120x40", ws, err)
	}
	if _, err := ptm.Write([]byte("mode con\r\nexit\r\n")); err != nil {
		t.Fatal(err)
	}
	out := conptyReadAll(t, ptm)
	if err := c.Wait(); err != nil {
		t.Errorf("Wait: %v", err)
	}
	if !strings.Contains(out, "120") {
		t.Errorf("mode con output %q does not show 120 columns", out)
	}
}

// TestConPTYCloseEndsProgram: closing the controller ends the started
// program, also one that ignores CTRL_CLOSE_EVENT (cmd.exe /k does, on
// the CI runners): it is terminated closeGrace after the close (#56).
func TestConPTYCloseEndsProgram(t *testing.T) {
	c := exec.Command(conptyCmdExe(t), "/q", "/k")
	ptm := conptyStart(t, c, nil)
	if ws, err := ptm.Size(); err != nil || ws.Col != 80 || ws.Row != 24 {
		t.Errorf("default Size = %+v, %v; want 80x24", ws, err)
	}
	ptm.Close()
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	limit := closeGrace + 10*time.Second
	select {
	case <-done:
	case <-time.After(limit):
		// Say whether the input relay saw the close and closed the
		// pseudo console (then cmd.exe ignored CTRL_CLOSE_EVENT), or
		// never got that far.
		ptm.con.mu.Lock()
		closed := ptm.con.hpc == 0
		ptm.con.mu.Unlock()
		c.Process.Kill()
		t.Fatalf("program still running %v after the controller was closed (pseudo console closed: %v)", limit, closed)
	}
}

// TestConPTYEnded: once the program has ended and the output is read, the
// size calls say so, File is nil, and Close still works.
func TestConPTYEnded(t *testing.T) {
	c := exec.Command(conptyCmdExe(t), "/c", "echo bye")
	ptm := conptyStart(t, c, nil)
	if ptm.File() != nil {
		t.Error("File is not nil")
	}
	conptyReadAll(t, ptm)
	c.Wait()
	// The relay closes the pseudo console a moment after the program ends.
	for end := time.Now().Add(conptyDeadline); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if _, err := ptm.Size(); err != nil {
			break
		}
	}
	if err := ptm.SetSize(Winsize{Col: 90, Row: 20}); !errors.Is(err, os.ErrInvalid) {
		t.Errorf("SetSize after the end: %v, want os.ErrInvalid", err)
	}
	if _, err := ptm.Size(); !errors.Is(err, os.ErrInvalid) {
		t.Errorf("Size after the end: %v, want os.ErrInvalid", err)
	}
	if err := ptm.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	if _, err := ptm.Read(make([]byte, 1)); !errors.Is(err, os.ErrClosed) {
		t.Errorf("Read after Close: %v, want os.ErrClosed", err)
	}
}

func TestConPTYRejects(t *testing.T) {
	cmd := conptyCmdExe(t)
	c := exec.Command(cmd, "/c", "echo")
	c.Stdout = io.Discard
	if _, err := Start(c, nil); !errors.Is(err, ErrUnsupported) || !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("Start with Stdout set: %v, want ErrUnsupported", err)
	}
	if c.Process != nil {
		t.Error("Start set c.Process on failure")
	}
	if _, _, err := Open(); !errors.Is(err, ErrUnsupported) {
		t.Errorf("Open: %v, want ErrUnsupported", err)
	}
	if _, err := new(Pty).ForegroundPgrp(); !errors.Is(err, ErrUnsupported) {
		t.Errorf("ForegroundPgrp: %v, want ErrUnsupported", err)
	}
	if err := new(Pty).SetSize(Winsize{Col: 80, Row: 24}); !errors.Is(err, os.ErrInvalid) {
		t.Errorf("SetSize on the zero Pty: %v, want os.ErrInvalid", err)
	}
	for _, f := range []uint32{createNewConsole, detachedProcess, createNoWindow} {
		c := exec.Command(cmd, "/c", "echo")
		c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: f}
		if _, err := Start(c, nil); !errors.Is(err, ErrUnsupported) {
			t.Errorf("Start with CreationFlags %#x: %v, want ErrUnsupported", f, err)
		}
	}
}

func TestConPTYOwnerOnlyPipe(t *testing.T) {
	sa, free, err := ownerOnly()
	if err != nil {
		t.Fatal(err)
	}
	defer free()
	if sa.SecurityDescriptor == 0 || sa.Length == 0 {
		t.Fatalf("ownerOnly = %+v", sa)
	}
	srv, cli, _, err := pipePair()
	if err != nil {
		t.Fatal(err)
	}
	syscall.CloseHandle(cli)
	syscall.CloseHandle(srv)
}

func TestConPTYHresult(t *testing.T) {
	if err := hresult("X", 0, nil); err != nil {
		t.Errorf("S_OK: %v", err)
	}
	// E_FAIL, with high bits set as a 64-bit register might hold.
	err := hresult("X", uintptr(0x80004005)|^uintptr(0xffffffff), nil)
	if err == nil || !strings.Contains(err.Error(), "HRESULT 0x80004005") {
		t.Errorf("E_FAIL: %v", err)
	}
	// HRESULT_FROM_WIN32(ERROR_ACCESS_DENIED).
	if err := hresult("X", 0x80070005, nil); !errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
		t.Errorf("E_ACCESSDENIED: %v", err)
	}
}

func TestConPTYHelpers(t *testing.T) {
	if got := fillSize(Winsize{}); got != (Winsize{Col: 80, Row: 24}) {
		t.Errorf("fillSize(zero) = %+v", got)
	}
	if got := fillSize(Winsize{Col: 65535, Row: 5, Xpixel: 9}); got != (Winsize{Col: 0x7fff, Row: 5, Xpixel: 9}) {
		t.Errorf("fillSize(big) = %+v", got)
	}
	if got := coord(Winsize{Col: 120, Row: 40}); got != 40<<16|120 {
		t.Errorf("coord = %#x", got)
	}
	b, err := envBlock([]string{"b=2", "A=1"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "A=1\x00b=2\x00\x00"; string(conptyRunes(b)) != want {
		t.Errorf("envBlock = %q, want %q", string(conptyRunes(b)), want)
	}
	if _, err := envBlock([]string{"A=\x00"}); err == nil {
		t.Error("envBlock accepted a NUL")
	}
}

func conptyRunes(b []uint16) []rune {
	r := make([]rune, len(b))
	for i, v := range b {
		r[i] = rune(v)
	}
	return r
}

// An empty Write does nothing. Passed on to the pipe it read as the end of
// the input, which ended the console and then the program.
func TestConPTYEmptyWrite(t *testing.T) {
	c := exec.Command(conptyCmdExe(t), "/q", "/k")
	ptm := conptyStart(t, c, nil)
	defer ptm.Close()
	go io.Copy(io.Discard, ptm)
	if _, err := ptm.Write(nil); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	if _, err := ptm.Size(); err != nil {
		t.Errorf("an empty Write ended the console: %v", err)
	}
}

// After Close the methods say so, as on the other systems.
func TestConPTYClosedErrors(t *testing.T) {
	c := exec.Command(conptyCmdExe(t), "/q", "/k")
	ptm := conptyStart(t, c, nil)
	if err := ptm.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := ptm.Size(); !errors.Is(err, os.ErrClosed) {
		t.Errorf("Size = %v, want os.ErrClosed", err)
	}
	if err := ptm.SetSize(Winsize{Col: 80, Row: 24}); !errors.Is(err, os.ErrClosed) {
		t.Errorf("SetSize = %v, want os.ErrClosed", err)
	}
	if err := ptm.SetReadDeadline(time.Now()); !errors.Is(err, os.ErrClosed) {
		t.Errorf("SetReadDeadline = %v, want os.ErrClosed", err)
	}
	if _, err := ptm.Read(make([]byte, 8)); !errors.Is(err, os.ErrClosed) {
		t.Errorf("Read = %v, want os.ErrClosed", err)
	}
}
