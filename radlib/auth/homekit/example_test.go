package homekit_test

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"git.radon.win/radon/radgo/radlib/auth/homekit"
)

// post is an Exchange over HTTP, as HomeKit accessories have it. It writes
// the requests itself, because an http.Client would go on reading from the
// connection when it is time to encrypt it.
func post(conn net.Conn, path string) homekit.Exchange {
	return func(ctx context.Context, message []byte) ([]byte, error) {
		if d, ok := ctx.Deadline(); ok {
			conn.SetDeadline(d)
			defer conn.SetDeadline(time.Time{})
		}
		req, err := http.NewRequestWithContext(ctx, "POST", "http://"+conn.RemoteAddr().String()+path, bytes.NewReader(message))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/pairing+tlv8")
		if err := req.Write(conn); err != nil {
			return nil, err
		}
		resp, err := http.ReadResponse(bufio.NewReader(conn), req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("status %s", resp.Status)
		}
		return io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	}
}

// Pair with an accessory once, and store id and peer afterwards.
func ExampleSetup() {
	conn, err := net.Dial("tcp", "192.0.2.7:51826")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer conn.Close()
	id := homekit.NewIdentity("")
	peer, err := homekit.Setup(context.Background(), post(conn, "/pair-setup"), "123-45-678", id)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Printf("paired with %q\n", peer.ID)
}

// Start an encrypted connection to an accessory that was paired before.
func ExampleVerify() {
	var id *homekit.Identity // both from storage
	var peer *homekit.Peer

	conn, err := net.Dial("tcp", "192.0.2.7:51826")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer conn.Close()
	s, err := homekit.Verify(context.Background(), post(conn, "/pair-verify"), id, peer)
	if err != nil {
		fmt.Println(err)
		return
	}
	secure := s.Conn(conn, homekit.Control)
	fmt.Fprint(secure, "GET /accessories HTTP/1.1\r\nHost: 192.0.2.7\r\n\r\n")
}

// A new Identity has a random key, and a random UUID if no name is given.
func ExampleNewIdentity() {
	id := homekit.NewIdentity("living room computer")
	fmt.Println(id.ID, len(id.Key))
	// Output: living room computer 64
}
