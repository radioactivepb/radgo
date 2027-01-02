package ftp

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"strings"
	"testing"
	"time"
)

// stallServer: RETR sends 10 bytes then stalls; on data close it answers 426.
// Every other command gets a canned reply.
func stallServer(t *testing.T, listing string) string {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	t.Cleanup(func() { ln.Close() })
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		br := bufio.NewReader(c)
		say := func(s string) { io.WriteString(c, s+"\r\n") }
		say("220 hi")
		var dl net.Listener
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				return
			}
			verb, _, _ := strings.Cut(strings.TrimSpace(line), " ")
			switch verb {
			case "USER":
				say("230 in")
			case "TYPE":
				say("200 ok")
			case "EPSV":
				dl, _ = net.Listen("tcp", "127.0.0.1:0")
				say(fmt.Sprintf("229 (|||%d|)", dl.Addr().(*net.TCPAddr).Port))
			case "RETR":
				say("150 go")
				d, _ := dl.Accept()
				d.Write([]byte("0123456789"))
				io.Copy(io.Discard, d) // until client closes
				d.Close()
				say("426 aborted")
			case "LIST":
				say("150 go")
				d, _ := dl.Accept()
				io.WriteString(d, listing)
				d.Close()
				say("226 done")
			case "PWD":
				say(`257 "/"`)
			default:
				say("200 ok")
			}
		}
	}()
	return ln.Addr().String()
}

// hung fails the test if ch does not deliver; the bound only detects a hang.
func within[T any](t *testing.T, what string, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(30 * time.Second):
		t.Fatalf("%s hung", what)
	}
	panic("unreachable")
}

// N1: reader.Close from another goroutine while Read is blocked.
func TestConcurrentReaderClose(t *testing.T) {
	c, err := Dial(context.Background(), stallServer(t, ""), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	r, err := c.Retrieve(context.Background(), "f", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(r, make([]byte, 10)); err != nil {
		t.Fatal(err)
	}
	readDone := make(chan error, 1)
	go func() { _, err := r.Read(make([]byte, 10)); readDone <- err }()
	closeDone := make(chan error, 1)
	go func() { closeDone <- r.Close() }()
	within(t, "reader Close", closeDone)
	if err := within(t, "blocked Read", readDone); err == nil {
		t.Error("Read after concurrent Close returned no error")
	}
	pwd := make(chan error, 1)
	go func() { _, err := c.CurrentDir(context.Background()); pwd <- err }()
	if err := within(t, "PWD", pwd); err != nil {
		t.Errorf("PWD after concurrent Close: %v", err)
	}
}

// N2: MaxListSize = MaxInt64 means "huge".
func TestMaxListHuge(t *testing.T) {
	c, err := Dial(context.Background(), stallServer(t, "a\r\nb\r\n"), &Options{MaxListSize: math.MaxInt64})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	lines, err := c.ListLines(context.Background(), "")
	if err != nil || len(lines) != 2 {
		t.Errorf("lines=%q err=%v, want 2 lines", lines, err)
	}
}

// N3: MaxReplySize = MaxInt means "huge".
func TestMaxReplyHuge(t *testing.T) {
	c, err := Dial(context.Background(), stallServer(t, ""), &Options{MaxReplySize: math.MaxInt})
	if err != nil {
		t.Fatalf("Dial: %v (ErrTooLarge=%v)", err, errors.Is(err, ErrTooLarge))
	}
	c.Close()
}

// N5: a 1xx reply to a simple command leaves the Conn unusable instead of
// pairing later replies with the wrong commands.
func TestPreliminaryReplyFailsConn(t *testing.T) {
	addr := scripted(t, "220 hi\r\n", "230 in\r\n", "150 working\r\n250 deleted\r\n", "257 \"/real\"\r\n")
	c, err := Dial(context.Background(), addr, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var re *ReplyError
	if err := c.Delete(context.Background(), "f"); !errors.As(err, &re) || re.Code != 150 {
		t.Fatalf("Delete: %v, want ReplyError 150", err)
	}
	d, err := c.CurrentDir(context.Background())
	if err == nil || errors.As(err, &re) {
		t.Errorf("CurrentDir after a 1xx reply: %q, %v; want the Conn's failure, not a stale reply", d, err)
	}
}

// slowDeadlineConn delays the deadline that ends I/O when a ctx ends.
type slowDeadlineConn struct{ net.Conn }

func (c slowDeadlineConn) SetDeadline(t time.Time) error {
	if !t.IsZero() && t.Before(time.Now()) {
		time.Sleep(50 * time.Millisecond)
	}
	return c.Conn.SetDeadline(t)
}

// A ctx that ends just as its call succeeds must not cut short a later
// call: the deadline it sets may come after the call's end.
func TestCancelAtEndOfCall(t *testing.T) {
	var cancel context.CancelFunc
	c, err := Dial(context.Background(), stallServer(t, ""), &Options{
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			conn, err := new(net.Dialer).DialContext(ctx, network, addr)
			return slowDeadlineConn{conn}, err
		},
		OnReply: func(string) {
			if cancel != nil {
				cancel()
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, stop := context.WithCancel(context.Background())
	cancel = stop
	if _, err := c.CurrentDir(ctx); err != nil {
		t.Fatalf("call whose reply came before the cancel: %v", err)
	}
	cancel = nil
	for end := time.Now().Add(150 * time.Millisecond); time.Now().Before(end); {
		if _, err := c.CurrentDir(context.Background()); err != nil {
			t.Fatalf("later call: %v", err)
		}
	}
}
