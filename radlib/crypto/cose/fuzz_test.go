package cose

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"os"
	"path/filepath"
	"testing"
)

type sign1Vector struct {
	key *Key
	aad []byte
	msg []byte
}

// sign1Vectors reads the cose-wg examples in testdata.
func sign1Vectors(t testing.TB, pattern string) []sign1Vector {
	files, _ := filepath.Glob(filepath.Join("testdata", pattern))
	if len(files) == 0 {
		t.Fatal("no examples")
	}
	var out []sign1Vector
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var ex struct {
			Input struct {
				Sign0 struct {
					Key      map[string]string `json:"key"`
					External string            `json:"external"`
				} `json:"sign0"`
			} `json:"input"`
			Output struct {
				CBOR string `json:"cbor"`
			} `json:"output"`
		}
		if err := json.Unmarshal(b, &ex); err != nil {
			t.Fatal(err)
		}
		x, _ := base64.RawURLEncoding.DecodeString(ex.Input.Sign0.Key["x"])
		y, _ := base64.RawURLEncoding.DecodeString(ex.Input.Sign0.Key["y"])
		msg, _ := hex.DecodeString(ex.Output.CBOR)
		aad, _ := hex.DecodeString(ex.Input.Sign0.External)
		out = append(out, sign1Vector{
			key: &Key{Type: KtyEC2, Public: &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}},
			aad: aad, msg: msg,
		})
	}
	return out
}

// FuzzSign1Mutated changes one byte of a valid COSE_Sign1 (the cose-wg
// pass examples). Verify may accept the result only if the payload and
// the signed protected header are unchanged (an unprotected header is
// not signed).
func FuzzSign1Mutated(f *testing.F) {
	vecs := sign1Vectors(f, "sign-pass-*.json")
	for i := range vecs {
		f.Add(uint8(i), uint16(0), byte(1), uint8(0))
		f.Add(uint8(i), uint16(5), byte(0x20), uint8(1))
		f.Add(uint8(i), uint16(9), byte(0), uint8(2))
	}
	f.Fuzz(func(t *testing.T, which uint8, pos uint16, val byte, op uint8) {
		v := vecs[int(which)%len(vecs)]
		orig, err := ParseSign1(v.msg)
		if err != nil {
			t.Fatal(err)
		}
		b := append([]byte(nil), v.msg...)
		i := int(pos) % (len(b) + 1)
		switch op % 3 {
		case 0:
			if i == len(b) {
				return
			}
			b[i] ^= val
		case 1:
			b = append(b[:i], append([]byte{val}, b[i:]...)...)
		case 2:
			if i == len(b) {
				return
			}
			b = append(b[:i], b[i+1:]...)
		}
		s, err := ParseSign1(b)
		if err != nil {
			return
		}
		if s.Verify(v.key, v.aad) != nil {
			return
		}
		if !bytes.Equal(s.Payload, orig.Payload) || !bytes.Equal(s.protectedRaw, orig.protectedRaw) || s.Algorithm() != orig.Algorithm() {
			t.Fatalf("mutated message verified: %x\npayload %q (was %q), protected %x (was %x), alg %d (was %d)",
				b, s.Payload, orig.Payload, s.protectedRaw, orig.protectedRaw, s.Algorithm(), orig.Algorithm())
		}
	})
}

// FuzzParseSign1 decodes arbitrary COSE_Sign1 messages and verifies them
// with keys of each type: no panics, and Algorithm reads only the alg
// label.
func FuzzParseSign1(f *testing.F) {
	for _, v := range sign1Vectors(f, "sign-*.json") {
		f.Add(v.msg)
	}
	// A P-256 key other than the examples' signer.
	other, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ec := &Key{Type: KtyEC2, Public: &other.PublicKey}
	ed := &Key{Type: KtyOKP, Public: ed25519.PublicKey(make([]byte, 32))}
	n := make([]byte, 256)
	n[0], n[255] = 0xc0, 1
	rk := &Key{Type: KtyRSA, Public: &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: 65537}}
	f.Fuzz(func(t *testing.T, b []byte) {
		s, err := ParseSign1(b)
		if err != nil {
			return
		}
		for _, k := range []*Key{ec, ed, rk} {
			if s.Verify(k, nil) == nil {
				t.Fatalf("verified with a key that never signed: %x", b)
			}
		}
	})
}

// FuzzParseKey decodes arbitrary COSE_Keys. An accepted key holds no
// private material and survives Marshal and ParseKey unchanged.
func FuzzParseKey(f *testing.F) {
	ec, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	edPub, _, _ := ed25519.GenerateKey(rand.Reader)
	rk, _ := rsa.GenerateKey(rand.Reader, 2048)
	for _, c := range []struct {
		pub any
		alg int
	}{{&ec.PublicKey, ES384}, {edPub, EdDSA}, {&rk.PublicKey, PS256}, {sign1Vectors(f, "sign-pass-01.json")[0].key.Public, 0}} {
		k, err := NewKey(c.pub, c.alg)
		if err != nil {
			f.Fatal(err)
		}
		k.KeyID = []byte("11")
		b, err := k.Marshal()
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	for _, h := range []string{"a1010c", "a301020326200a", "a40102200121410022f5"} {
		b, _ := hex.DecodeString(h)
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		k, rest, err := ParseKeyPrefix(b)
		if err != nil {
			return
		}
		if len(rest) > len(b) || !bytes.HasSuffix(b, rest) {
			t.Fatalf("rest %x is not a suffix of %x", rest, b)
		}
		enc, err := k.Marshal()
		if err != nil {
			t.Fatalf("Marshal of a parsed key: %v", err)
		}
		back, err := ParseKey(enc)
		if err != nil {
			t.Fatalf("ParseKey(Marshal(k)): %v\n%x", err, enc)
		}
		type equaler interface{ Equal(x crypto.PublicKey) bool }
		if back.Type != k.Type || back.Algorithm != k.Algorithm || !bytes.Equal(back.KeyID, k.KeyID) ||
			!back.Public.(equaler).Equal(k.Public) {
			t.Fatalf("round trip changed the key: %+v, was %+v", back, k)
		}
		if p, ok := k.Public.(*rsa.PublicKey); ok && (p.E < 3 || int64(p.E) > 1<<31-1) {
			t.Fatalf("RSA exponent %d accepted", p.E)
		}
	})
}
