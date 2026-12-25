//go:build linux || darwin

package pty

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// helperEnv makes the test binary act as a child program instead of
// running the tests; see TestMain.
const helperEnv = "RADLIB_PTY_TEST_HELPER"

// deadline bounds how long a test waits for its child; past it the
// child is killed and the test fails instead of hanging.
const deadline = 30 * time.Second

// TestMain runs the helper child when helperEnv is set. The helper is
// Go code, so unlike a shell it opens no terminal by itself: a shell
// may (bash opens ttyname(0) without O_NOCTTY at startup, which makes
// the terminal its controlling terminal if it leads a session that has
// none), which would hide what Start did.
func TestMain(m *testing.M) {
	switch os.Getenv(helperEnv) {
	case "":
		os.Exit(m.Run())
	case "quiet":
		os.Exit(0)
	case "bye":
		os.Stdout.WriteString("bye")
		os.Exit(0)
	case "ctty":
		// Whether standard output is a terminal, and whether the
		// process has a controlling terminal (/dev/tty opens only
		// then, and opening it never makes one).
		var ws Winsize
		if ioctl(os.Stdout, syscall.TIOCGWINSZ, unsafe.Pointer(&ws)) == nil {
			os.Stdout.WriteString("tty\n")
		}
		if f, err := os.Open("/dev/tty"); err == nil {
			f.Close()
			os.Stdout.WriteString("ctty\n")
		} else {
			os.Stdout.WriteString("none\n")
		}
		os.Exit(0)
	}
	os.Stderr.WriteString("unknown helper\n")
	os.Exit(2)
}

// helper returns a command that runs the test binary as helper mode.
func helper(t *testing.T, mode string) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Skip("no test executable:", err)
	}
	c := exec.Command(exe)
	c.Env = append(os.Environ(), helperEnv+"="+mode)
	return c
}

// wait waits for c, killing it and failing the test if it has not
// exited by the deadline. ptm is closed on the deadline too, which
// releases a child stuck in exit on macOS (see run).
func wait(t *testing.T, c *exec.Cmd, ptm *Pty) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(deadline):
		c.Process.Kill()
		ptm.Close()
		<-done
		t.Fatalf("child %v did not exit within %v; killed", c.Args, deadline)
		return nil
	}
}

// openOrSkip opens a pair, skipping where the sandbox has no ptys.
func openOrSkip(t *testing.T) (ptm *Pty, tty *os.File) {
	t.Helper()
	ptm, tty, err := Open()
	if err != nil {
		t.Skip("no ptys here:", err)
	}
	t.Cleanup(func() { ptm.Close(); tty.Close() })
	return ptm, tty
}

func shOrSkip(t *testing.T) string {
	t.Helper()
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	openOrSkip(t)
	return sh
}

// drain copies everything ptm yields into a buffer until the read
// fails, and returns a function that waits for that and returns the
// buffer with CRs removed. The controller must be read while the child
// runs: on macOS a session leader's exit waits until the output it left
// in the terminal (an echo, say) has been read, or the controller is
// closed, so a caller that waits before it reads never sees the exit.
func drain(t *testing.T, ptm *Pty) func() string {
	t.Helper()
	var out bytes.Buffer
	done := make(chan error, 1)
	go func() { _, err := io.Copy(&out, ptm); done <- err }()
	return func() string {
		t.Helper()
		select {
		case err := <-done:
			// The output ends once the child's side is closed
			// everywhere, and that is no error on any system.
			if err != nil {
				t.Errorf("read: %v", err)
			}
		case <-time.After(deadline):
			ptm.Close()
			<-done
			t.Errorf("controller still open %v after the child exited", deadline)
		}
		return strings.ReplaceAll(out.String(), "\r", "")
	}
}

// run starts c on a pty and returns all it wrote, with CRs removed.
func run(t *testing.T, c *exec.Cmd, opt *Options) string {
	t.Helper()
	ptm, err := Start(c, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer ptm.Close()
	output := drain(t, ptm)
	if err := wait(t, c, ptm); err != nil {
		t.Errorf("wait: %v", err)
	}
	return output()
}

// A pty pair carries bytes both ways and its size reaches the other side.
func TestOpen(t *testing.T) {
	ptm, tty := openOrSkip(t)
	if err := ptm.SetSize(Winsize{Col: 91, Row: 33, Xpixel: 910, Ypixel: 660}); err != nil {
		t.Fatal(err)
	}
	var ws Winsize
	if err := ioctl(tty, syscall.TIOCGWINSZ, unsafe.Pointer(&ws)); err != nil {
		t.Fatal(err)
	}
	if ws != (Winsize{Col: 91, Row: 33, Xpixel: 910, Ypixel: 660}) {
		t.Errorf("size %+v", ws)
	}
	if _, err := ptm.Write([]byte("hi\n")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 16)
	n, err := tty.Read(buf)
	if err != nil || string(buf[:n]) != "hi\n" {
		t.Fatalf("read %q, %v", buf[:n], err)
	}
	if _, err := tty.Write([]byte("back\n")); err != nil {
		t.Fatal(err)
	}
	// The controller reads the terminal's echo of "hi", then "back".
	var got []byte
	for !bytes.HasSuffix(got, []byte("back\r\n")) {
		n, err := ptm.Read(buf)
		if err != nil {
			t.Fatalf("read %q, %v", got, err)
		}
		got = append(got, buf[:n]...)
	}
	if string(got) != "hi\r\nback\r\n" {
		t.Errorf("controller read %q", got)
	}
}

// The end of the output is io.EOF itself, after all that was written, and
// stays so.
func TestReadEOF(t *testing.T) {
	ptm, tty := openOrSkip(t)
	// Blocking, as the terminal side a program gets is (os/exec calls Fd):
	// macOS drops what is unread when a non-blocking one is closed. The
	// blocking close waits for the reader, so it runs beside it.
	tty.Fd()
	go func() {
		tty.WriteString("bye")
		tty.Close()
	}()
	watchdog := time.AfterFunc(deadline, func() { ptm.Close() })
	defer watchdog.Stop()
	if got, err := io.ReadAll(ptm); string(got) != "bye" || err != nil {
		t.Errorf("ReadAll = %q, %v; want \"bye\" and no error", got, err)
	}
	for range 2 {
		if n, err := ptm.Read(make([]byte, 8)); n != 0 || err != io.EOF {
			t.Errorf("Read at the end = %d, %v; want 0, io.EOF", n, err)
		}
	}
}

// What a short program wrote is all there, even when the reading starts
// after it has nothing left to do but exit. macOS keeps it only about
// 0.6 s for a program like this one (see Start), so there the reading
// starts sooner. (With -race the program lingers a second before it
// exits.)
func TestStartReadLate(t *testing.T) {
	late := time.Second
	if runtime.GOOS == "darwin" {
		late = 200 * time.Millisecond
	}
	ptm, err := Start(helper(t, "bye"), nil)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) {
		t.Skip("no ptys here:", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer ptm.Close()
	watchdog := time.AfterFunc(deadline, func() { ptm.Close() })
	defer watchdog.Stop()
	time.Sleep(late)
	if got, err := io.ReadAll(ptm); string(got) != "bye" || err != nil {
		t.Errorf("ReadAll = %q, %v; want \"bye\" and no error", got, err)
	}
}

// With NoCtty a program's exit does not wait for its output to be read,
// and macOS would drop it. It is there however late the reading starts,
// and the end still comes. Start keeps the terminal side for this on
// macOS; the test turns that on everywhere, to run it on Linux too.
func TestStartNoCttyReadLate(t *testing.T) {
	was := holdsTerminal
	holdsTerminal = true
	t.Cleanup(func() { holdsTerminal = was })
	for _, tc := range []struct {
		mode, want string
		viaFile    bool
	}{{"bye", "bye", false}, {"bye", "bye", true}, {"quiet", "", false}, {"quiet", "", true}} {
		c := helper(t, tc.mode)
		ptm, err := Start(c, &Options{NoCtty: true})
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) {
			t.Skip("no ptys here:", err)
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := wait(t, c, ptm); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		watchdog := time.AfterFunc(deadline, func() { ptm.Close() })
		var r io.Reader = ptm
		if tc.viaFile {
			r = ptm.File()
		}
		got, err := io.ReadAll(r)
		if tc.viaFile && errors.Is(err, syscall.EIO) {
			err = nil // the system's own end, on Linux
		}
		if string(got) != tc.want || err != nil {
			t.Errorf("%s, File %v: ReadAll = %q, %v; want %q and no error", tc.mode, tc.viaFile, got, err, tc.want)
		}
		watchdog.Stop()
		ptm.Close()
	}
}

// Two reads at once both see the end, whichever of them gets the output,
// while Start still keeps the terminal side.
func TestStartNoCttyTwoReaders(t *testing.T) {
	was := holdsTerminal
	holdsTerminal = true
	t.Cleanup(func() { holdsTerminal = was })
	c := helper(t, "bye")
	ptm, err := Start(c, &Options{NoCtty: true})
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) {
		t.Skip("no ptys here:", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer ptm.Close()
	if err := wait(t, c, ptm); err != nil {
		t.Fatal(err)
	}
	ends := make(chan error, 2)
	for range 2 {
		go func() {
			b := make([]byte, 8)
			for {
				if _, err := ptm.Read(b); err != nil {
					ends <- err
					return
				}
			}
		}()
	}
	for range 2 {
		select {
		case err := <-ends:
			if err != io.EOF {
				t.Errorf("Read = %v, want io.EOF", err)
			}
		case <-time.After(deadline):
			t.Fatal("a Read did not end")
		}
	}
}

// A read deadline ends a Read, also while Start keeps the terminal side,
// and the output is still there afterwards.
func TestReadDeadline(t *testing.T) {
	was := holdsTerminal
	holdsTerminal = true
	t.Cleanup(func() { holdsTerminal = was })
	c := helper(t, "bye")
	ptm, err := Start(c, &Options{NoCtty: true})
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) {
		t.Skip("no ptys here:", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer ptm.Close()
	if err := wait(t, c, ptm); err != nil {
		t.Fatal(err)
	}
	if n, err := ptm.Write(nil); n != 0 || err != nil {
		t.Errorf("Write(nil) = %d, %v", n, err)
	}
	if err := ptm.SetReadDeadline(time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := ptm.Read(make([]byte, 8)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("Read = %v, want os.ErrDeadlineExceeded", err)
	}
	time.Sleep(time.Second)
	if err := ptm.SetReadDeadline(time.Now().Add(deadline)); err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(ptm); string(got) != "bye" || err != nil {
		t.Errorf("ReadAll = %q, %v; want \"bye\" and no error", got, err)
	}
}

// No method of Pty takes the descriptor off the poller, as os.File's Fd
// does: Close still ends a Read that is waiting.
func TestCloseUnblocksReadAfterMethods(t *testing.T) {
	ptm, _ := openOrSkip(t)
	if err := ptm.SetSize(Winsize{Col: 80, Row: 24}); err != nil {
		t.Error(err)
	}
	if ws, err := ptm.Size(); err != nil || ws != (Winsize{Col: 80, Row: 24}) {
		t.Errorf("Size = %+v, %v", ws, err)
	}
	if on, err := ptm.Canonical(); err != nil || !on {
		t.Errorf("Canonical = %v, %v; a new terminal reads lines", on, err)
	}
	ptm.ForegroundPgrp() // no session has this terminal: any answer will do
	if f := ptm.File(); f == nil {
		t.Error("File is nil")
	} else if _, err := f.SyscallConn(); err != nil {
		t.Error(err)
	}
	done := make(chan error, 1)
	go func() { _, err := ptm.Read(make([]byte, 1)); done <- err }()
	time.Sleep(50 * time.Millisecond) // the Read is waiting now
	closed := make(chan error, 1)
	go func() { closed <- ptm.Close() }()
	for range 2 {
		select {
		case err := <-done:
			if !errors.Is(err, os.ErrClosed) {
				t.Errorf("Read = %v, want os.ErrClosed", err)
			}
		case err := <-closed:
			if err != nil {
				t.Errorf("Close: %v", err)
			}
		case <-time.After(deadline):
			t.Fatal("Close did not end the Read")
		}
	}
	if err := ptm.SetSize(Winsize{Col: 1, Row: 1}); !errors.Is(err, os.ErrClosed) {
		t.Errorf("SetSize after Close = %v, want os.ErrClosed", err)
	}
	if err := ptm.SetReadDeadline(time.Now()); !errors.Is(err, os.ErrClosed) {
		t.Errorf("SetReadDeadline after Close = %v, want os.ErrClosed", err)
	}
	if n, err := ptm.Write(nil); n != 0 || err != nil {
		t.Errorf("Write of nothing after Close = %d, %v", n, err)
	}
}

// The zero Pty gives errors, not panics.
func TestZeroPty(t *testing.T) {
	var p Pty
	_, e1 := p.Read(make([]byte, 1))
	_, e2 := p.Write([]byte("x"))
	_, e3 := p.Size()
	for i, err := range []error{e1, e2, e3, p.SetSize(Winsize{}), p.Close()} {
		if !errors.Is(err, os.ErrInvalid) {
			t.Errorf("call %d: %v, want os.ErrInvalid", i, err)
		}
	}
}

// Close unblocks a Read on the controller.
func TestCloseUnblocksRead(t *testing.T) {
	ptm, _ := openOrSkip(t)
	done := make(chan error, 1)
	go func() { _, err := ptm.Read(make([]byte, 1)); done <- err }()
	ptm.Close()
	if err := <-done; !errors.Is(err, os.ErrClosed) {
		t.Errorf("read after close: %v", err)
	}
}

// A started program sees the pty as its controlling terminal, at the
// size given, and leads its own session.
func TestStart(t *testing.T) {
	sh := shOrSkip(t)
	c := exec.Command(sh, "-c", "stty size; test -t 0 && echo tty; exec 3</dev/tty && echo ctty")
	got := run(t, c, &Options{Size: Winsize{Col: 77, Row: 19}})
	if got != "19 77\ntty\nctty\n" {
		t.Errorf("output %q", got)
	}
}

// With NoCtty the program has the pty as standard input but no
// controlling terminal, and Stdin may be set. The child is the test
// binary, not a shell: bash opens its terminal at startup without
// O_NOCTTY and so takes it as its controlling terminal itself, which
// NoCtty does not and cannot prevent (see Options.NoCtty).
func TestStartNoCtty(t *testing.T) {
	sh := shOrSkip(t)
	if got := run(t, helper(t, "ctty"), &Options{NoCtty: true}); got != "tty\nnone\n" {
		t.Errorf("NoCtty: output %q", got)
	}
	if got := run(t, helper(t, "ctty"), nil); got != "tty\nctty\n" {
		t.Errorf("default: output %q", got)
	}
	c := exec.Command(sh, "-c", "cat; echo done")
	c.Stdin = strings.NewReader("from stdin\n")
	if got := run(t, c, &Options{NoCtty: true}); got != "from stdin\ndone\n" {
		t.Errorf("output %q", got)
	}
}

// Start keeps the caller's other SysProcAttr fields, and refuses a set
// Stdin when the pty is to be the controlling terminal.
func TestStartAttrs(t *testing.T) {
	sh := shOrSkip(t)
	c := exec.Command(sh, "-c", "echo hi")
	c.Stdin = strings.NewReader("")
	if _, err := Start(c, nil); !errors.Is(err, ErrStdin) {
		t.Errorf("Stdin set: %v", err)
	}
	c = exec.Command(sh, "-c", "echo hi")
	c.SysProcAttr = &syscall.SysProcAttr{Noctty: false, Setsid: false}
	attrs := c.SysProcAttr
	if got := run(t, c, nil); got != "hi\n" {
		t.Errorf("output %q", got)
	}
	if c.SysProcAttr != attrs || !attrs.Setsid || !attrs.Setctty {
		t.Errorf("SysProcAttr %+v", c.SysProcAttr)
	}
}

// The started program is the terminal's foreground process group.
func TestForegroundPgrp(t *testing.T) {
	sh := shOrSkip(t)
	c := exec.Command(sh, "-c", "read x")
	ptm, err := Start(c, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ptm.Close()
	pgrp, err := ptm.ForegroundPgrp()
	if err != nil {
		t.Error(err)
	} else if pgrp != c.Process.Pid {
		t.Errorf("foreground %d, child %d", pgrp, c.Process.Pid)
	}
	output := drain(t, ptm)
	if _, err := ptm.Write([]byte("\n")); err != nil {
		t.Error(err)
	}
	if err := wait(t, c, ptm); err != nil {
		t.Error(err)
	}
	output()
}
