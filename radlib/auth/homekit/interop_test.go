package homekit_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/auth/homekit"
)

// These two run only against servers written by others:
//
//   - RADLIB_HOMEKIT_PAIRAP is the address of the server-example of pair_ap
//     (https://github.com/ejurgensen/pair_ap), the pairing of OwnTone. It
//     speaks RTSP and does AirPlay's transient pairing. The PIN is 3939.
//   - RADLIB_HOMEKIT_HAP is the address of radlib/internal/interop/hap.py,
//     an accessory made with HAP-python. It speaks HTTP. The PIN is
//     123-45-678, and it pairs only once until its state file is removed.
//
// Both last passed on December 26, 2026, with pair_ap's main branch of that
// day and HAP-python 6.0.1.

type client struct {
	t     *testing.T
	c     net.Conn
	br    *bufio.Reader
	proto string
	cseq  int
}

func dial(t *testing.T, addr, proto string) *client {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	_ = c.SetDeadline(time.Now().Add(30 * time.Second))
	return &client{t: t, c: c, br: bufio.NewReader(c), proto: proto}
}

func (c *client) do(method, path string, body []byte) ([]byte, error) {
	c.cseq++
	req := fmt.Sprintf("%s %s %s\r\nHost: test\r\nCSeq: %d\r\nX-Apple-HKP: 3\r\nContent-Length: %d\r\nContent-Type: application/octet-stream\r\n\r\n%s",
		method, path, c.proto, c.cseq, len(body), body)
	if _, err := io.WriteString(c.c, req); err != nil {
		return nil, err
	}
	// The answers are alike but for the protocol's name.
	line, err := c.br.ReadString('\n')
	if err != nil {
		return nil, err
	}
	_, rest, _ := strings.Cut(line, " ")
	r, err := http.ReadResponse(bufio.NewReader(io.MultiReader(strings.NewReader("HTTP/1.1 "+rest), c.br)), &http.Request{Method: method})
	if err != nil {
		return nil, err
	}
	n := max(r.ContentLength, 0)
	b := make([]byte, n)
	if _, err := io.ReadFull(r.Body, b); err != nil {
		return nil, err
	}
	if r.StatusCode != 200 {
		return nil, errors.New(r.Status)
	}
	return b, nil
}

func (c *client) post(path string) homekit.Exchange {
	return func(_ context.Context, m []byte) ([]byte, error) { return c.do("POST", path, m) }
}

func (c *client) encrypt(s *homekit.Session) {
	c.c = s.Conn(c.c, homekit.Control)
	c.br = bufio.NewReader(c.c)
}

func pairAndVerify(t *testing.T, addr, proto, pin string) *client {
	ctx := context.Background()
	id := homekit.NewIdentity("")
	if _, err := homekit.Setup(ctx, dial(t, addr, proto).post("/pair-setup"), pin[:len(pin)-1]+"0", id); err == nil {
		t.Error("paired with a wrong PIN")
	} else {
		t.Logf("wrong PIN: %v", err)
	}
	peer, err := homekit.Setup(ctx, dial(t, addr, proto).post("/pair-setup"), pin, id)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("paired with %s", peer.ID)
	if _, err := homekit.Verify(ctx, dial(t, addr, proto).post("/pair-verify"), homekit.NewIdentity(""), peer); err == nil {
		t.Error("verified as a stranger")
	} else {
		t.Logf("as a stranger: %v", err)
	}
	c := dial(t, addr, proto)
	s, err := homekit.Verify(ctx, c.post("/pair-verify"), id, peer)
	if err != nil {
		t.Fatal(err)
	}
	c.encrypt(s)
	return c
}

func TestInteropPairAP(t *testing.T) {
	addr := os.Getenv("RADLIB_HOMEKIT_PAIRAP")
	if addr == "" {
		t.Skip("RADLIB_HOMEKIT_PAIRAP is not set")
	}
	// Many times, as the numbers' leading zero bytes matter.
	for range 300 {
		c := dial(t, addr, "RTSP/1.0")
		s, err := homekit.SetupTransient(context.Background(), c.post("/pair-setup"), homekit.TransientPIN)
		if err != nil {
			t.Fatal(err)
		}
		c.encrypt(s)
		for range 3 {
			if _, err := c.do("OPTIONS", "*", nil); err != nil {
				t.Fatal(err)
			}
		}
		_ = c.c.Close()
	}
	c := pairAndVerify(t, addr, "RTSP/1.0", homekit.TransientPIN)
	if _, err := c.do("OPTIONS", "*", nil); err != nil {
		t.Fatal(err)
	}
}

func TestInteropHAP(t *testing.T) {
	addr := os.Getenv("RADLIB_HOMEKIT_HAP")
	if addr == "" {
		t.Skip("RADLIB_HOMEKIT_HAP is not set")
	}
	c := pairAndVerify(t, addr, "HTTP/1.1", "123-45-678")
	b, err := c.do("GET", "/accessories", nil)
	if err != nil || !strings.Contains(string(b), "Interop") {
		t.Fatalf("%q %v", b, err)
	}
	t.Logf("%d bytes of accessories", len(b))
}
