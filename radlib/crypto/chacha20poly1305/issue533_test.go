package chacha20poly1305

import (
	"bytes"
	"testing"
)

// Issue #533: XORKeyStream let the 32-bit block counter wrap, so the
// block after counter 0xffffffff reused the keystream of block 0 (in the
// AEAD that is the Poly1305 key block), and Seal and Open took messages
// of any length. Now they panic, as golang.org/x/crypto does.
func TestIssue533CounterOverflowPanics(t *testing.T) {
	key := bytes.Repeat([]byte{1}, 32)
	nonce := make([]byte, 12)
	for _, c := range []struct {
		counter uint32
		n       int
		panics  bool
	}{
		{0xffffffff, 0, false},
		{0xffffffff, 1, false},
		{0xffffffff, 64, false}, // the last block itself is fine
		{0xffffffff, 65, true},
		{0xffffffff, 128, true},
		{0xfffffffe, 128, false},
		{0xfffffffe, 129, true},
		{0, 4096, false},
	} {
		out := make([]byte, c.n)
		got := func() (p any) {
			defer func() { p = recover() }()
			XORKeyStream(out, out, key, nonce, c.counter)
			return nil
		}()
		if (got != nil) != c.panics {
			t.Errorf("counter %#x, %d bytes: panic = %v, want panic = %v", c.counter, c.n, got, c.panics)
		}
		if c.panics && got != "chacha20: counter overflow" {
			t.Errorf("counter %#x, %d bytes: panic value %v", c.counter, c.n, got)
		}
		if c.panics && !bytes.Equal(out, make([]byte, c.n)) {
			t.Errorf("counter %#x, %d bytes: wrote keystream before the panic", c.counter, c.n)
		}
	}

	// The last block is not the first one again.
	last, first := make([]byte, 64), make([]byte, 64)
	XORKeyStream(last, last, key, nonce, 0xffffffff)
	XORKeyStream(first, first, key, nonce, 0)
	if bytes.Equal(last, first) {
		t.Error("block 0xffffffff equals block 0")
	}
}

// The AEAD limits cannot be reached in a test (256 GiB), so the test
// checks the two comparisons Seal and Open make.
func TestIssue533MessageLimits(t *testing.T) {
	const most = 1<<38 - 64 // RFC 8439 section 2.8: 2^32-1 blocks of 64 bytes
	if plaintextTooLarge(most) || !plaintextTooLarge(most+1) {
		t.Errorf("plaintext limit is not %d bytes", uint64(most))
	}
	if ciphertextTooLarge(most+Overhead) || !ciphertextTooLarge(most+Overhead+1) {
		t.Errorf("ciphertext limit is not %d bytes", uint64(most+Overhead))
	}
	if plaintextTooLarge(0) || ciphertextTooLarge(Overhead) {
		t.Error("an empty message is too large")
	}
}
