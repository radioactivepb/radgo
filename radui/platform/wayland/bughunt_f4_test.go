//go:build unix

package wayland

import (
	"encoding/binary"
	"io"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"
)

// #205: libwayland-server takes requests of at most 4096 bytes and
// destroys a client that sends a longer one. A long title or app id is
// cut on a UTF-8 boundary; a request that cannot be cut is refused.
func TestRequestSizeLimit(t *testing.T) {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	client, server := fileConn(t, fds[0]), fileConn(t, fds[1])
	defer server.Close()
	c := NewConn(client).conn
	defer c.Close()
	top := &Toplevel{}
	c.Register(&top.Proxy, top)

	// readReq reads one request and returns its opcode and string argument.
	readReq := func() (uint16, string) {
		t.Helper()
		server.SetReadDeadline(time.Now().Add(5 * time.Second))
		var h [12]byte
		if _, err := io.ReadFull(server, h[:]); err != nil {
			t.Fatal(err)
		}
		size := int(binary.LittleEndian.Uint32(h[4:]) >> 16)
		if size > maxRequest {
			t.Fatalf("request of %d bytes sent, the compositor takes at most %d", size, maxRequest)
		}
		body := make([]byte, size-12)
		if _, err := io.ReadFull(server, body); err != nil {
			t.Fatal(err)
		}
		n := int(binary.LittleEndian.Uint32(h[8:]))
		return uint16(binary.LittleEndian.Uint32(h[4:])), string(body[:n-1])
	}

	long := strings.Repeat("a", 4082) + strings.Repeat("é", 1000) // é is 2 bytes
	for _, tc := range []struct {
		name string
		set  func(string) error
		op   uint16
	}{{"SetTitle", top.SetTitle, 2}, {"SetAppID", top.SetAppID, 3}} {
		if err := tc.set(long); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		op, got := readReq()
		if op != tc.op || !utf8.ValidString(got) || !strings.HasPrefix(long, got) || len(got) != 4082 {
			t.Errorf("%s: op %d, %d bytes, valid UTF-8 %v; want op %d, the first 4082 bytes", tc.name, op, len(got), utf8.ValidString(got), tc.op)
		}
	}
	// The longest title that fits is sent whole: exactly 4096 bytes.
	fit := strings.Repeat("b", maxString)
	if err := top.SetTitle(fit); err != nil {
		t.Fatal(err)
	}
	if _, got := readReq(); got != fit {
		t.Errorf("a %d-byte title was cut to %d", len(fit), len(got))
	}

	// A mime type cannot be cut: Offer refuses it and sends nothing.
	src := &DataSource{}
	c.Register(&src.Proxy, src)
	if err := src.Offer(strings.Repeat("x", maxString+1)); err == nil {
		t.Error("Offer of a mime type too long for a request: no error")
	}
	if err := src.Offer("text/plain"); err != nil {
		t.Fatal(err)
	}
	if op, got := readReq(); op != 0 || got != "text/plain" {
		t.Errorf("after the refused offer the next request is op %d %q, want op 0 \"text/plain\"", op, got)
	}
}
