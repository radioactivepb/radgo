package qr

import (
	"bytes"
	"math/rand/v2"
	"testing"
)

func TestRS(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for iter := 0; iter < 2000; iter++ {
		nsym := 2 + rng.IntN(29)
		data := make([]byte, 1+rng.IntN(120))
		for i := range data {
			data[i] = byte(rng.Uint32())
		}
		block := append(append([]byte(nil), data...), rsEncode(data, rsGenerator(nsym))...)
		orig := append([]byte(nil), block...)
		if n, ok := rsCorrect(block, nsym); !ok || n != 0 {
			t.Fatalf("clean block: %d %v", n, ok)
		}
		nerr := rng.IntN(nsym/2 + 1)
		for _, p := range rng.Perm(len(block))[:nerr] {
			block[p] ^= byte(1 + rng.IntN(255))
		}
		n, ok := rsCorrect(block, nsym)
		if !ok || n != nerr || !bytes.Equal(block, orig) {
			t.Fatalf("iter %d: nsym %d errors %d: got %d %v, equal %v", iter, nsym, nerr, n, ok, bytes.Equal(block, orig))
		}
	}
}

// TestRSKnown checks the encoder against the ISO 18004 annex I example
// (version 1-M, "01234567").
func TestRSKnown(t *testing.T) {
	data := []byte{0x10, 0x20, 0x0C, 0x56, 0x61, 0x80, 0xEC, 0x11, 0xEC, 0x11, 0xEC, 0x11, 0xEC, 0x11, 0xEC, 0x11}
	want := []byte{0xA5, 0x24, 0xD4, 0xC1, 0xED, 0x36, 0xC7, 0x87, 0x2C, 0x55}
	if got := rsEncode(data, rsGenerator(10)); !bytes.Equal(got, want) {
		t.Errorf("got % X want % X", got, want)
	}
}
