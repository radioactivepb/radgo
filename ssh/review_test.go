package ssh

import (
	"bufio"
	"encoding/pem"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// A KEXINIT too short to hold the cookie must be an error, not a panic.
func TestShortKexInit(t *testing.T) {
	for _, payload := range [][]byte{{msgKexInit}, append([]byte{msgKexInit}, make([]byte, 16)...), append([]byte{msgKexInit}, make([]byte, 40)...)} {
		cl, srv := net.Pipe()
		go func() {
			go func() {
				b := make([]byte, 4096)
				for {
					if _, err := srv.Read(b); err != nil {
						return
					}
				}
			}()
			srv.Write([]byte("SSH-2.0-test\r\n"))
			plainCipher{}.writePacket(0, srv, payload)
			time.Sleep(200 * time.Millisecond)
			srv.Close()
		}()
		tr := &transport{conn: cl, br: bufio.NewReader(cl), cfg: &ClientConfig{}}
		if err := tr.handshake(); err == nil {
			t.Errorf("handshake accepted a %d byte KEXINIT", len(payload))
		}
		cl.Close()
	}
}

// Truncated and bit-flipped keys must fail cleanly.
func TestParsePrivateKeyMalformed(t *testing.T) {
	for _, f := range []string{"client_ed25519", "client_enc", "rsa.pem", "ec384.pem"} {
		blk, _ := pem.Decode(readFile(t, f))
		for i := 0; i < len(blk.Bytes); i++ {
			ParsePrivateKey(pem.EncodeToMemory(&pem.Block{Type: blk.Type, Bytes: blk.Bytes[:i]}), nil)
			if f != "client_enc" || i%16 == 0 {
				b := append([]byte(nil), blk.Bytes...)
				b[i] ^= 0xff
				ParsePrivateKey(pem.EncodeToMemory(&pem.Block{Type: blk.Type, Bytes: b}), []byte("x"))
			}
		}
	}
}

// The server may not send more than the window it was given, and unread
// data must not be acknowledged (which would let the buffer grow forever).
func TestChannelWindow(t *testing.T) {
	cl, srv := net.Pipe()
	defer cl.Close()
	defer srv.Close()
	go func() {
		b := make([]byte, 4096)
		for {
			if _, err := srv.Read(b); err != nil {
				return
			}
		}
	}()
	c := &Client{t: &transport{conn: cl, rc: plainCipher{}, wc: plainCipher{}}, chans: map[uint32]*Channel{}}
	ch := &Channel{c: c, lwin: chanWindow, replies: make(chan bool, 1)}
	ch.cond = sync.NewCond(&ch.mu)
	data := buf(nil).bytes(make([]byte, chanMaxPacket))
	for i := 0; i < chanWindow/chanMaxPacket; i++ {
		if err := ch.handle(msgChannelData, &rd{b: data}); err != nil {
			t.Fatalf("packet %d within the window refused: %v", i, err)
		}
	}
	if ch.lwinUsed != 0 || ch.lwin != 0 {
		t.Fatalf("unread data was acknowledged: used %d window %d", ch.lwinUsed, ch.lwin)
	}
	err := ch.handle(msgChannelData, &rd{b: data})
	if err == nil || !strings.Contains(err.Error(), "window") {
		t.Fatalf("data beyond the window: %v", err)
	}
	// Reading returns the space.
	p := make([]byte, chanWindow)
	n, _ := ch.Read(p)
	if n != chanWindow || ch.lwin != chanWindow {
		t.Fatalf("read %d, window %d", n, ch.lwin)
	}
	// Unread stderr is bounded and does not pin the window.
	ext := buf(nil).u32(1).bytes(make([]byte, chanMaxPacket))
	for i := 0; i < 4*chanWindow/chanMaxPacket; i++ {
		if err := ch.handle(msgChannelExtendedData, &rd{b: ext}); err != nil {
			t.Fatalf("stderr packet %d: %v", i, err)
		}
	}
	if len(ch.stderr) > maxStderrBuf {
		t.Fatalf("stderr buffer grew to %d", len(ch.stderr))
	}
}
