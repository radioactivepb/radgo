//go:build linux || darwin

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
	case "ctty":
		// Whether standard output is a terminal, and whether the
		// process has a controlling terminal (/dev/tty opens only
		// then, and opening it never makes one).
		if _, err := Size(os.Stdout); err == nil {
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
func wait(t *testing.T, c *exec.Cmd, ptm *os.File) error {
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
func openOrSkip(t *testing.T) (ptm, tty *os.File) {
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
func drain(t *testing.T, ptm *os.File) func() string {
	t.Helper()
	var out bytes.Buffer
	done := make(chan error, 1)
	go func() { _, err := io.Copy(&out, ptm); done <- err }()
	return func() string {
		t.Helper()
		select {
		case err := <-done:
			// The read ends once the child's side is closed
			// everywhere: EIO on Linux.
			if err != nil && !errors.Is(err, syscall.EIO) {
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
	if err := SetSize(ptm, Winsize{Col: 91, Row: 33, Xpixel: 910, Ypixel: 660}); err != nil {
		t.Fatal(err)
	}
	ws, err := Size(tty)
	if err != nil {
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
	pgrp, err := ForegroundPgrp(ptm)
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
