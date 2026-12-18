package blowfish

import (
	"encoding/hex"
	"testing"
)

// Eric Young's Blowfish ECB test vectors (key, plaintext, ciphertext),
// https://www.schneier.com/wp-content/uploads/2015/12/vectors-2.txt
var ecb = []struct{ key, pt, ct string }{
	{"0000000000000000", "0000000000000000", "4ef997456198dd78"},
	{"ffffffffffffffff", "ffffffffffffffff", "51866fd5b85ecb8a"},
	{"3000000000000000", "1000000000000001", "7d856f9a613063f2"},
	{"1111111111111111", "1111111111111111", "2466dd878b963c9d"},
	{"0123456789abcdef", "1111111111111111", "61f9c3802281b096"},
	{"1111111111111111", "0123456789abcdef", "7d0cc630afda1ec7"},
	{"fedcba9876543210", "0123456789abcdef", "0aceab0fc6a0a28d"},
	{"7ca110454a1a6e57", "01a1d6d039776742", "59c68245eb05282b"},
	{"0131d9619dc1376e", "5cd54ca83def57da", "b1b8cc0b250f09a0"},
}

func TestECB(t *testing.T) {
	for _, v := range ecb {
		key, _ := hex.DecodeString(v.key)
		pt, _ := hex.DecodeString(v.pt)
		c := NewCipher(key)
		got := make([]byte, BlockSize)
		c.Encrypt(got, pt)
		if hex.EncodeToString(got) != v.ct {
			t.Errorf("key %s pt %s: got %x, want %s", v.key, v.pt, got, v.ct)
		}
	}
}

// The tables are pi's hex digits; spot-check both ends.
func TestTables(t *testing.T) {
	if initP[0] != 0x243f6a88 || initP[17] != 0x8979fb1b || initS[0][0] != 0xd1310ba6 || initS[3][255] != 0x3ac372e6 {
		t.Fatalf("tables are wrong: %08x %08x %08x %08x", initP[0], initP[17], initS[0][0], initS[3][255])
	}
}

// A zero salt makes ExpandSaltedKey the same as ExpandKey.
func TestZeroSalt(t *testing.T) {
	key := []byte("bcrypt key")
	a, b := InitState(), InitState()
	a.ExpandKey(key)
	b.ExpandSaltedKey(key, make([]byte, 16))
	if *a != *b {
		t.Fatal("zero salt differs from plain key schedule")
	}
}
