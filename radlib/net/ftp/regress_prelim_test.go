package ftp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"testing"
)

// dataServer listens for one passive data connection, writes payload and
// closes it. It returns the port.
func dataServerOnce(t *testing.T, payload string) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		c.Write([]byte(payload))
		c.Close()
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

// notOutOfStep fails when err is a *ReplyError for PWD carrying the
// reply code meant for an earlier command (the session is off by one).
func notOutOfStep(t *testing.T, what string, dir string, err error, staleCode int) {
	t.Helper()
	var re *ReplyError
	if errors.As(err, &re) && re.Code == staleCode {
		t.Fatalf("%s: PWD got the previous command's reply (%v): session out of step, Conn still marked usable", what, err)
	}
	if err == nil {
		t.Fatalf("%s: PWD succeeded with %q after an unexpected 1xx; want the Conn failed", what, dir)
	}
}

// A 1xx reply to EPSV (no data transfer) leaves the Conn usable and one
// reply behind, the bug N5 fixed in expect() only.
func TestPrelimEPSVPreliminaryDesync(t *testing.T) {
	ctx := context.Background()
	addr := scripted(t, "220 hi\r\n", "230 in\r\n", "200 type\r\n",
		"150 wait\r\n229 Entering Extended Passive Mode (|||1|)\r\n",
		"257 \"/real\"\r\n")
	c := dial(t, addr, nil)
	_, err := c.ListLines(ctx, "")
	t.Logf("List: %v", err)
	dir, err := c.CurrentDir(ctx)
	t.Logf("CurrentDir: %q %v", dir, err)
	notOutOfStep(t, "EPSV 150", dir, err, 229)
}

// A 1xx reply to EPRT goes on to PORT, which then reads EPRT's final
// reply; the transfer command reads PORT's reply.
func TestPrelimEPRTPreliminaryDesync(t *testing.T) {
	ctx := context.Background()
	addr := scripted(t, "220 hi\r\n", "230 in\r\n", "200 type\r\n",
		"150 wait\r\n200 EPRT ok\r\n", // EPRT
		"200 PORT ok\r\n",             // PORT, reads "200 EPRT ok"
		"550 no such file\r\n",        // LIST, reads "200 PORT ok"
		"257 \"/real\"\r\n")
	c := dial(t, addr, &Options{Active: true})
	_, err := c.ListLines(ctx, "")
	t.Logf("List: %v", err)
	dir, err := c.CurrentDir(ctx)
	t.Logf("CurrentDir: %q %v", dir, err)
	notOutOfStep(t, "EPRT 150", dir, err, 550)
}

// A second 1xx before a transfer's final reply (e.g. a 110 restart
// marker) is skipped; the transfer succeeds and the session stays in step.
func TestPrelimFinishTransferSkips(t *testing.T) {
	ctx := context.Background()
	port := dataServerOnce(t, "a\r\nb\r\n")
	addr := scripted(t, "220 hi\r\n", "230 in\r\n", "200 type\r\n",
		fmt.Sprintf("229 Entering Extended Passive Mode (|||%d|)\r\n", port),
		"150 opening\r\n110 MARK 1 = 1\r\n226 done\r\n",
		"257 \"/real\"\r\n")
	c := dial(t, addr, nil)
	lines, err := c.ListLines(ctx, "")
	if err != nil || len(lines) != 2 {
		t.Fatalf("List: %q %v", lines, err)
	}
	dir, err := c.CurrentDir(ctx)
	if err != nil || dir != "/real" {
		t.Fatalf("CurrentDir: %q %v", dir, err)
	}
}
