package sftp

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// evilServer answers INIT, then hands every request to reply.
func evilServer(t *testing.T, reply func(typ byte, id uint32, body []byte) []byte) *Client {
	t.Helper()
	cl, srv := net.Pipe()
	go func() {
		defer srv.Close()
		for {
			var lb [4]byte
			if _, err := io.ReadFull(srv, lb[:]); err != nil {
				return
			}
			p := make([]byte, binary.BigEndian.Uint32(lb[:]))
			if _, err := io.ReadFull(srv, p); err != nil {
				return
			}
			if p[0] == fxpInit {
				srv.Write([]byte{0, 0, 0, 5, fxpVersion, 0, 0, 0, 3})
				continue
			}
			out := reply(p[0], binary.BigEndian.Uint32(p[1:]), p[5:])
			go srv.Write(out)
		}
	}()
	c, err := NewClient(cl)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// A STATUS reply without a status code is not success.
func TestTruncatedStatus(t *testing.T) {
	c := evilServer(t, func(_ byte, id uint32, _ []byte) []byte { return pkt(fxpStatus, id, nil) })
	if err := c.Remove("/x"); err == nil {
		t.Fatal("truncated STATUS treated as success")
	}
}

// A server must not be able to make a download spin or exceed its range.
func TestDownloadBadData(t *testing.T) {
	for name, n := range map[string]int{"empty": 0, "oversized": chunk + 1} {
		c := evilServer(t, func(_ byte, id uint32, _ []byte) []byte {
			d := make([]byte, n)
			return pkt(fxpData, id, append(binary.BigEndian.AppendUint32(nil, uint32(n)), d...))
		})
		done := make(chan error, 1)
		var out bytes.Buffer
		go func() {
			_, err := c.Download("h", 0, 100_000, &out)
			done <- err
		}()
		select {
		case err := <-done:
			if err == nil {
				t.Errorf("%s DATA accepted", name)
			}
			if out.Len() > 100_000 {
				t.Errorf("%s: wrote %d bytes for a 100000 byte range", name, out.Len())
			}
		case <-time.After(testutil.Scale(5 * time.Second)):
			t.Fatalf("%s DATA: download did not finish", name)
		}
	}
}
