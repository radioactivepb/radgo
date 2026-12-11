package jose

import (
	"bytes"
	"math"
	"testing"
)

// TestMaxDecompressedNegativeUnlimited is issue #108 (DECISIONS.md,
// 2026-12-09): zero MaxDecompressed means DefaultMaxDecompressed, and a
// negative value means no limit. In v0.5.1 a negative value refused
// every compressed token, and math.MaxInt64 overflowed limit+1 and
// returned an empty plaintext with no error.
func TestMaxDecompressedNegativeUnlimited(t *testing.T) {
	k := make([]byte, 16)
	big := bytes.Repeat([]byte{'a'}, DefaultMaxDecompressed+1)
	j, err := Encrypt(big, &EncryptOptions{Encryption: A128GCM, Compress: true}, Recipient{Algorithm: A128KW, Key: k})
	if err != nil {
		t.Fatal(err)
	}
	c, err := j.Compact()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		max int64
		ok  bool
	}{{0, false}, {DefaultMaxDecompressed, false}, {-1, true}, {math.MinInt64, true}, {math.MaxInt64, true}, {DefaultMaxDecompressed + 1, true}} {
		pt, _, err := DecryptCompact(c, k, &DecryptOptions{KeyAlgorithms: []string{A128KW}, MaxDecompressed: tc.max})
		if tc.ok && (err != nil || !bytes.Equal(pt, big)) {
			t.Errorf("MaxDecompressed %d: %d bytes, %v", tc.max, len(pt), err)
		}
		if !tc.ok && err == nil {
			t.Errorf("MaxDecompressed %d: %d bytes accepted", tc.max, len(pt))
		}
	}
}

// TestMaxPBES2CountNegativeUnlimited: zero MaxPBES2Count means
// DefaultMaxPBES2Count, and a negative value means no cap. In v0.5.1 a
// negative value refused every PBES2 token.
func TestMaxPBES2CountNegativeUnlimited(t *testing.T) {
	c, err := EncryptCompact([]byte("x"), PBES2_HS256_A128, A128GCM, "pw", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, max := range []int{-1, math.MinInt} {
		pt, _, err := DecryptCompact(c, "pw", &DecryptOptions{KeyAlgorithms: []string{PBES2_HS256_A128}, MaxPBES2Count: max})
		if err != nil || string(pt) != "x" {
			t.Errorf("MaxPBES2Count %d: %q, %v", max, pt, err)
		}
	}
	if testing.Short() {
		return
	}
	// A count over the default: refused by zero, accepted by -1.
	j, err := Encrypt([]byte("y"), &EncryptOptions{Encryption: A128GCM}, Recipient{Algorithm: PBES2_HS256_A128, Key: "pw", PBES2Count: DefaultMaxPBES2Count + 1})
	if err != nil {
		t.Fatal(err)
	}
	c, err = j.Compact()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := DecryptCompact(c, "pw", &DecryptOptions{KeyAlgorithms: []string{PBES2_HS256_A128}}); err == nil {
		t.Error("MaxPBES2Count 0: p2c over DefaultMaxPBES2Count accepted")
	}
	if pt, _, err := DecryptCompact(c, "pw", &DecryptOptions{KeyAlgorithms: []string{PBES2_HS256_A128}, MaxPBES2Count: -1}); err != nil || string(pt) != "y" {
		t.Errorf("MaxPBES2Count -1: %q, %v", pt, err)
	}
}
