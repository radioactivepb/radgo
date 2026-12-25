package ssh

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"math"
	"net"
	"testing"
)

// memConn records what is written to it.
type memConn struct {
	net.Conn // nil: only Write and Close are used
	bytes.Buffer
}

func (c *memConn) Write(p []byte) (int, error) { return c.Buffer.Write(p) }
func (c *memConn) Read(p []byte) (int, error)  { return c.Buffer.Read(p) }
func (c *memConn) Close() error                { return nil }

// One set of keys never protects two packets with the same sequence number.
func TestPacketLimit(t *testing.T) {
	newCipher := func() packetCipher {
		c, err := newChaCha(make([]byte, 64))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	conn := &memConn{}
	w := &transport{conn: conn, wc: newCipher()}
	msg := []byte{msgIgnore, 1, 2, 3}
	if err := w.write(msg); err != nil {
		t.Fatal(err)
	}
	first := bytes.Clone(conn.Bytes())
	conn.Reset()
	// As after the packets with numbers 1 to 2^32-2.
	w.wseq, w.wpkts = math.MaxUint32, math.MaxUint32
	var err error
	for range 2 {
		if err = w.write(msg); err != nil {
			break
		}
	}
	if err == nil || conn.Len() != 0 {
		t.Errorf("wrote %d bytes at the limit, error %v; first packet repeated: %v", conn.Len(), err, bytes.HasSuffix(conn.Bytes(), first))
	}

	// The first packet, sent again when its number comes round.
	r := &transport{rc: newCipher(), br: bufio.NewReader(bytes.NewReader(bytes.Repeat(first, 2)))}
	if _, err := r.readRaw(); err != nil {
		t.Fatal(err)
	}
	r.rseq, r.rpkts = 0, math.MaxUint32
	if p, err := r.readRaw(); err == nil {
		t.Errorf("read a repeated packet %v", p)
	}
}

// A key exchange starts the count again, in both directions.
func TestPacketLimitRekey(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no TCP loopback: %v", err)
	}
	defer ln.Close()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	const enc, packets = "chacha20-poly1305@openssh.com", 20
	srvErr := make(chan error, 1)
	go func() {
		srvErr <- func() error {
			conn, err := ln.Accept()
			if err != nil {
				return err
			}
			defer conn.Close()
			s := &rekeyServer{conn: conn, br: bufio.NewReader(conn), key: key}
			if err := s.start(enc); err != nil {
				return err
			}
			if err := s.kex(enc); err != nil {
				return err
			}
			for range packets {
				if err := s.write([]byte{msgRequestFailure}); err != nil {
					return err
				}
				if _, err := s.expect(msgRequestFailure); err != nil {
					return err
				}
			}
			return nil
		}()
	}()
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	cfg := &ClientConfig{User: "u", HostKeyCallback: func(string, net.Addr, PublicKey) error { return nil }}
	tr := &transport{conn: conn, br: bufio.NewReader(conn), cfg: cfg}
	if err := tr.handshake(); err != nil {
		t.Fatal(err)
	}
	if err := (&Client{t: tr}).authenticate(); err != nil {
		t.Fatal(err)
	}
	// Room for the key exchange's own packets, but not for the rest.
	tr.rpkts, tr.wpkts = maxPackets-10, maxPackets-10
	for i := range packets {
		p, err := tr.readPacket()
		if err != nil {
			t.Fatalf("packet %d: %v", i, err)
		}
		if err := tr.write(p); err != nil {
			t.Fatalf("packet %d: %v", i, err)
		}
	}
	if err := recv(t, srvErr, "the server"); err != nil {
		t.Errorf("server: %v", err)
	}
}
