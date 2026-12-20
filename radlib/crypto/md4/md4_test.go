package md4

import (
	"encoding/hex"
	"strings"
	"testing"
)

func TestRFC1320(t *testing.T) {
	for in, want := range map[string]string{
		"":                              "31d6cfe0d16ae931b73c59d7e0c089c0",
		"a":                             "bde52cb31de33e46245e05fbdbd6fb24",
		"abc":                           "a448017aaf21d8525fc10ae87aa6729d",
		"message digest":                "d9130a8164549fe818874806e1c7014b",
		"abcdefghijklmnopqrstuvwxyz":    "d79e1c308aa5bbcdeea8ed63df412da9",
		strings.Repeat("1234567890", 8): "e33b4ddc9c38f2199c3e7b164fcc0536",
	} {
		s := Sum([]byte(in))
		if got := hex.EncodeToString(s[:]); got != want {
			t.Errorf("%q: %s", in, got)
		}
	}
}

// Writes that leave a partial block buffered must not lose it.
func TestSplitWrites(t *testing.T) {
	in := []byte("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789")
	const want = "043f8582f241db351ce627e153e7f0e4" // RFC 1320
	big := []byte(strings.Repeat(string(in), 20))
	whole := Sum(big)
	for step := 1; step < 130; step++ {
		h := New()
		for i := 0; i < len(in); i += step {
			h.Write(in[i:min(len(in), i+step)])
		}
		if got := hex.EncodeToString(h.Sum(nil)); got != want {
			t.Fatalf("step %d: %s", step, got)
		}
		h.Reset()
		for i := 0; i < len(big); i += step {
			h.Write(big[i:min(len(big), i+step)])
		}
		if got := hex.EncodeToString(h.Sum(nil)); got != hex.EncodeToString(whole[:]) {
			t.Fatalf("big, step %d: %s", step, got)
		}
	}
}
