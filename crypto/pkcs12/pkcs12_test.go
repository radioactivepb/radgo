package pkcs12

import (
	"bytes"
	"encoding/hex"
	"os"
	"testing"
)

func TestRC2Vectors(t *testing.T) {
	// RFC 2268 section 5
	cases := []struct {
		key  string
		bits int
		pt   string
		ct   string
	}{
		{"0000000000000000", 63, "0000000000000000", "ebb773f993278eff"},
		{"ffffffffffffffff", 64, "ffffffffffffffff", "278b27e42e2f0d49"},
		{"3000000000000000", 64, "1000000000000001", "30649edf9be7d2c2"},
		{"88", 64, "0000000000000000", "61a8a244adacccf0"},
		{"88bca90e90875a7f0f79c384627bafb2", 128, "0000000000000000", "2269552ab0f85ca6"},
	}
	for _, c := range cases {
		k, _ := hex.DecodeString(c.key)
		pt, _ := hex.DecodeString(c.pt)
		b := newRC2(k, c.bits)
		got := make([]byte, 8)
		b.Encrypt(got, pt)
		if hex.EncodeToString(got) != c.ct {
			t.Errorf("key %s: got %x want %s", c.key, got, c.ct)
		}
		back := make([]byte, 8)
		b.Decrypt(back, got)
		if !bytes.Equal(back, pt) {
			t.Errorf("key %s: decrypt mismatch", c.key)
		}
	}
}

func TestDecodeOpenSSL(t *testing.T) {
	for _, c := range []struct {
		file, pass string
		chain      int
	}{
		{"modern.p12", "s3cret", 1},
		{"legacy.p12", "s3cret", 0},
		{"des.p12", "s3cret", 0},
		{"empty.p12", "", 0},
	} {
		data, err := os.ReadFile("testdata/" + c.file)
		if err != nil {
			t.Fatal(err)
		}
		key, leaf, chain, err := Decode(data, c.pass)
		if err != nil {
			t.Errorf("%s: %v", c.file, err)
			continue
		}
		if key == nil || leaf == nil || len(chain) != c.chain {
			t.Errorf("%s: key %T leaf %v chain %d", c.file, key, leaf != nil, len(chain))
		}
		if c.pass != "" {
			if _, _, _, err := Decode(data, "wrong"); err != ErrIncorrectPassword {
				t.Errorf("%s: wrong password gave %v", c.file, err)
			}
		}
	}
}
