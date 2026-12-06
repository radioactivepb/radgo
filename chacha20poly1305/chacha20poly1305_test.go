package chacha20poly1305

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
)

type vector struct {
	K, N, AD, PT, CT, KS string
	Ctr                  uint32
}

func unhex(t *testing.T, s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestVectors(t *testing.T) {
	data, err := os.ReadFile("testdata/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var vs []vector
	if err := json.Unmarshal(data, &vs); err != nil {
		t.Fatal(err)
	}
	for i, v := range vs {
		k, n, ad, pt := unhex(t, v.K), unhex(t, v.N), unhex(t, v.AD), unhex(t, v.PT)
		a, err := New(k)
		if err != nil {
			t.Fatal(err)
		}
		ct := a.Seal(nil, n, pt, ad)
		if !bytes.Equal(ct, unhex(t, v.CT)) {
			t.Fatalf("vector %d: seal mismatch", i)
		}
		got, err := a.Open(nil, n, ct, ad)
		if err != nil || !bytes.Equal(got, pt) {
			t.Fatalf("vector %d: open failed: %v", i, err)
		}
		if len(ct) > 0 {
			ct[len(ct)-1] ^= 1
			if _, err := a.Open(nil, n, ct, ad); err == nil {
				t.Fatalf("vector %d: tampered ciphertext accepted", i)
			}
		}
		ks := make([]byte, len(pt))
		XORKeyStream(ks, pt, k, n, v.Ctr)
		if !bytes.Equal(ks, unhex(t, v.KS)) {
			t.Fatalf("vector %d: keystream mismatch", i)
		}
	}
}
