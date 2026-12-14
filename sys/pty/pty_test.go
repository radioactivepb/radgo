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
)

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

// run starts script on a pty and returns all it wrote, with CRs removed.
func run(t *testing.T, c *exec.Cmd, opt *Options) string {
	t.Helper()
	ptm, err := Start(c, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer ptm.Close()
	var out bytes.Buffer
	done := make(chan error, 1)
	go func() { _, err := io.Copy(&out, ptm); done <- err }()
	if err := c.Wait(); err != nil {
		t.Errorf("wait: %v", err)
	}
	// The read ends once the child's side is closed everywhere: EIO on
	// Linux.
	if err := <-done; err != nil && !errors.Is(err, syscall.EIO) {
		t.Errorf("read: %v", err)
	}
	return strings.ReplaceAll(out.String(), "\r", "")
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
// controlling terminal, and Stdin may be set.
func TestStartNoCtty(t *testing.T) {
	sh := shOrSkip(t)
	c := exec.Command(sh, "-c", "test -t 1 && echo tty; (exec 3</dev/tty) 2>/dev/null && echo ctty || echo none")
	if got := run(t, c, &Options{NoCtty: true}); got != "tty\nnone\n" {
		t.Errorf("output %q", got)
	}
	c = exec.Command(sh, "-c", "cat; echo done")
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
	ptm.Write([]byte("\n"))
	if err := c.Wait(); err != nil {
		t.Error(err)
	}
}
