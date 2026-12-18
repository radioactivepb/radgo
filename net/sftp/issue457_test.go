package sftp

import (
	"encoding/binary"
	"io"
	"net"
	"testing"
)

// A server that answers READ with as many bytes as asked (as the protocol
// allows) must not kill the Client when the caller asked for more than a
// reply may carry (#457).
func TestIssue457BigRead(t *testing.T) {
	cli, srv := net.Pipe()
	go func() {
		pkt := func() (byte, []byte) {
			var lb [4]byte
			if _, err := io.ReadFull(srv, lb[:]); err != nil {
				return 0, nil
			}
			p := make([]byte, binary.BigEndian.Uint32(lb[:]))
			if _, err := io.ReadFull(srv, p); err != nil {
				return 0, nil
			}
			return p[0], p[1:]
		}
		send := func(typ byte, body []byte) {
			b := binary.BigEndian.AppendUint32(nil, uint32(len(body)+1))
			srv.Write(append(append(b, typ), body...))
		}
		pkt()
		send(fxpVersion, binary.BigEndian.AppendUint32(nil, 3))
		for {
			typ, body := pkt()
			if typ == 0 {
				return
			}
			id := body[:4]
			switch typ {
			case fxpRead:
				n := binary.BigEndian.Uint32(body[len(body)-4:])
				d := append(append([]byte{}, id...), binary.BigEndian.AppendUint32(nil, n)...)
				send(fxpData, append(d, make([]byte, n)...))
			default: // STATUS OK
				send(fxpStatus, append(append([]byte{}, id...), 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0))
			}
		}
	}()
	c, err := NewClient(cli)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if d, err := c.ReadAt("h", 0, 512<<10); err != nil || len(d) != 512<<10 {
		t.Fatalf("512 KiB read: %d %v", len(d), err)
	}
	if d, err := c.ReadAt("h", 0, maxRead); err != nil || len(d) != maxRead {
		t.Fatalf("maxRead read: %d %v", len(d), err)
	}
	for _, n := range []uint32{maxRead + 1, 2 << 20, ^uint32(0)} {
		d, err := c.ReadAt("h", 0, n)
		if err != nil || len(d) != maxRead {
			t.Fatalf("ReadAt n=%d: %d bytes, %v; want %d bytes", n, len(d), err, maxRead)
		}
	}
	if err := c.Remove("x"); err != nil {
		t.Fatalf("client unusable after a big ReadAt: Remove: %v", err)
	}
}
