//go:build linux

package pty

import (
	"bytes"
	"io"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// A pty pair carries bytes both ways and its size reaches the child side.
func TestOpen(t *testing.T) {
	ptm, tty, err := Open()
	if err != nil {
		t.Skip("no ptys here:", err)
	}
	defer ptm.Close()
	defer tty.Close()
	if err := Setsize(ptm, &Winsize{Col: 91, Row: 33}); err != nil {
		t.Fatal(err)
	}
	ws, err := Getsize(tty)
	if err != nil {
		t.Fatal(err)
	}
	if ws.Col != 91 || ws.Row != 33 {
		t.Errorf("size %dx%d", ws.Col, ws.Row)
	}
	if _, err := ptm.Write([]byte("hi\n")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 16)
	n, err := tty.Read(buf)
	if err != nil || string(buf[:n]) != "hi\n" {
		t.Fatalf("read %q, %v", buf[:n], err)
	}
}

// A started program sees the pty as its terminal, at the size given.
func TestStart(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	if _, _, err := Open(); err != nil {
		t.Skip("no ptys here:", err)
	}
	c := exec.Command(sh, "-c", "stty size; test -t 0 && echo tty")
	ptm, err := Start(c, &Winsize{Col: 77, Row: 19})
	if err != nil {
		t.Fatal(err)
	}
	defer ptm.Close()
	var out bytes.Buffer
	done := make(chan struct{})
	go func() { io.Copy(&out, ptm); close(done) }() // EIO once the child exits
	if err := c.Wait(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		ptm.Close()
		<-done
	}
	got := strings.ReplaceAll(out.String(), "\r", "")
	if !strings.Contains(got, "19 77\n") || !strings.Contains(got, "tty\n") {
		t.Errorf("output %q", got)
	}
}
