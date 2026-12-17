package ssh

import (
	"bufio"
	"crypto/rand"
	"crypto/rsa"
	"math/big"
	"net"
	"testing"
	"time"
)

// Regression test for #360; the text below describes the bug it caught.
// The server's KEX reply carries the host key and a signature over H, and
// kex() verifies that signature before HostKeyCallback runs. ParsePublicKey
// has a lower bound for ssh-rsa moduli but no upper bound, and rsaPub.Verify
// left-pads a short signature to the modulus size, so a server (or anyone on
// the path, before any authentication) picks how long the client computes.
// A 256 KiB packet fits a modulus of about 2 million bits; 262144 bits is
// used here to keep the test short.
func TestHugeRSAHostKeyRefused(t *testing.T) {
	const bits = 262144
	nb := make([]byte, bits/8)
	rand.Read(nb)
	nb[0] |= 0x80
	nb[len(nb)-1] |= 1
	n := new(big.Int).SetBytes(nb)
	blob := buf(nil).str("ssh-rsa").mpint(big.NewInt(65537)).mpint(n)
	if len(blob) > maxPacket/2 {
		t.Fatal("test key does not fit a packet")
	}
	if _, err := ParsePublicKey(blob); err == nil {
		t.Fatalf("ParsePublicKey accepted a %d-bit ssh-rsa key", bits)
	}
	// The cap itself, and a signature longer than the modulus.
	k, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	over := new(big.Int).Lsh(big.NewInt(1), maxRSABits) // maxRSABits+1 bits
	if _, err := ParsePublicKey(buf(nil).str("ssh-rsa").mpint(big.NewInt(65537)).mpint(over.Or(over, big.NewInt(1)))); err == nil {
		t.Errorf("ParsePublicKey accepted a %d-bit key", maxRSABits+1)
	}
	hk, err := ParsePublicKey(buf(nil).str("ssh-rsa").mpint(big.NewInt(int64(k.E))).mpint(k.N))
	if err != nil {
		t.Fatal(err)
	}
	if err := hk.Verify([]byte("x"), buf(nil).str("rsa-sha2-256").bytes(make([]byte, 129))); err == nil {
		t.Error("a signature longer than the modulus verified")
	}
	sig := buf(nil).str("rsa-sha2-256").bytes([]byte{1})
	start := time.Now()
	err = hk.Verify(make([]byte, 32), sig)
	if d := time.Since(start); d > time.Second {
		t.Fatalf("verifying a 9-byte signature against a %d-bit ssh-rsa host key took %v (err: %v)", bits, d, err)
	}
}

// Regression test for #363; the text below describes the bug it caught.
// Close sends DISCONNECT under the write lock before it closes the
// connection. When another goroutine's write is stalled (a peer that has
// stopped reading), Close waits for that write, which waits for Close: the
// one call that could abort the stuck write never returns. With Dial the
// caller has no conn of its own to close either.
func TestCloseNotBlockedByStalledWrite(t *testing.T) {
	cl, srv := net.Pipe() // a write blocks until the peer reads, as TCP does once its buffers are full
	defer srv.Close()
	defer cl.Close()
	c := &Client{t: &transport{conn: cl, br: bufio.NewReader(cl), rc: plainCipher{}, wc: plainCipher{}},
		chans: map[uint32]*Channel{}, done: make(chan struct{}), globalCh: make(chan []byte, 1)}
	writing := make(chan error, 1)
	go func() { writing <- c.t.write(buf{msgIgnore}.str("the server is not reading")) }()
	time.Sleep(100 * time.Millisecond) // the write holds wmu now
	closed := make(chan struct{})
	go func() { c.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("Client.Close has not returned after 2s: it waits for the stalled write it should abort")
	}
	if err := <-writing; err == nil {
		t.Fatal("stalled write succeeded")
	}
}
