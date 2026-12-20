package cose

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/encoding/cbor"
)

// The sign1-tests of github.com/cose-wg/Examples.
func TestSign1Examples(t *testing.T) {
	files, _ := filepath.Glob("testdata/sign-*.json")
	if len(files) == 0 {
		t.Fatal("no examples")
	}
	for _, f := range files {
		b, _ := os.ReadFile(f)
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
		json.Unmarshal(b, &ex)
		k := ex.Input.Sign0.Key
		x, _ := base64.RawURLEncoding.DecodeString(k["x"])
		y, _ := base64.RawURLEncoding.DecodeString(k["y"])
		key := &Key{Type: KtyEC2, Public: &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}}
		msg, _ := hex.DecodeString(ex.Output.CBOR)
		aad, _ := hex.DecodeString(ex.Input.Sign0.External)
		pass := strings.Contains(f, "pass")
		s, err := ParseSign1(msg)
		if err == nil {
			err = s.Verify(key, aad)
		}
		if pass && err != nil {
			t.Errorf("%s: %v", f, err)
		}
		if !pass && err == nil {
			t.Errorf("%s: verified", f)
		}
	}
}

func TestKeysRoundTrip(t *testing.T) {
	ec, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	_, ed, _ := ed25519.GenerateKey(rand.Reader)
	rk, _ := rsa.GenerateKey(rand.Reader, 2048)
	cases := []struct {
		alg int
		key any
	}{{ES384, ec}, {EdDSA, ed}, {PS256, rk}, {RS512, rk}}
	for _, c := range cases {
		var pub any
		switch k := c.key.(type) {
		case *ecdsa.PrivateKey:
			pub = &k.PublicKey
		case ed25519.PrivateKey:
			pub = k.Public()
		case *rsa.PrivateKey:
			pub = &k.PublicKey
		}
		ck, err := NewKey(pub, c.alg)
		if err != nil {
			t.Fatal(err)
		}
		enc, err := ck.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		back, err := ParseKey(enc)
		if err != nil {
			t.Fatal(err)
		}
		if back.Algorithm != c.alg {
			t.Fatal(back.Algorithm)
		}
		msg, err := SignSign1(c.key.(crypto.Signer), c.alg, []byte("payload"), []byte("aad"), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		s, err := ParseSign1(msg)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Verify(back, []byte("aad")); err != nil {
			t.Fatalf("%d: %v", c.alg, err)
		}
		if err := s.Verify(back, []byte("other")); err == nil {
			t.Fatal("wrong aad verified")
		}
	}
}

func TestBadKeys(t *testing.T) {
	for _, h := range []string{
		"a1010c",               // kty 12
		"a301020326200a",       // EC2 crv as int but no x
		"a40102200121410022f5", // short x
		"a3010120072158200000000000000000000000000000000000000000000000000000000000000000",                                                                           // Ed448
		"a501020326200121582000000000000000000000000000000000000000000000000000000000000000002258200000000000000000000000000000000000000000000000000000000000000000", // not on curve
	} {
		b, _ := hex.DecodeString(h)
		if _, err := ParseKey(b); err == nil {
			t.Errorf("%s accepted", h)
		}
	}
}

// A credential public key comes from the client. An RSA modulus of any
// size would make every later verification as slow as the client likes.
func TestOversizedRSAKeyRejected(t *testing.T) {
	n := make([]byte, 4096) // 32768 bits
	n[0], n[len(n)-1] = 0x80, 1
	k := &Key{Type: KtyRSA, Algorithm: RS256, Public: &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: 65537}}
	b, err := k.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseKey(b); err == nil {
		t.Fatal("32768-bit RSA key accepted")
	}
}

// A message cannot pick SHA-1 (RS1) for a key that is not marked for it.
func TestSign1RefusesRS1(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	s := &Sign1{Payload: []byte("p")}
	s.protectedRaw, _ = cbor.Marshal(map[any]any{1: RS1})
	s.Protected = map[any]any{uint64(1): int64(RS1)}
	tbs, _ := s.toBeSigned(nil)
	d := sha1.Sum(tbs)
	s.Signature, err = rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA1, d[:])
	if err != nil {
		t.Fatal(err)
	}
	k, _ := NewKey(&priv.PublicKey, 0)
	if err := s.Verify(k, nil); err == nil {
		t.Fatal("COSE_Sign1 with RS1 verified with an unmarked key")
	}
}

// An RSA exponent over 2^31-1 was accepted: crypto/rsa can never verify
// with it, and on 386 int(e) wrapped (0xffffffff became -1), so the key
// did not survive Marshal and ParseKey.
func TestRSAExponentRange(t *testing.T) {
	n := make([]byte, 256)
	n[0], n[255] = 0xc0, 1
	for _, e := range [][]byte{{0x80, 0, 0, 1}, {0xff, 0xff, 0xff, 0xff}} {
		b, _ := cbor.Marshal(map[int]any{1: KtyRSA, -1: n, -2: e})
		if k, err := ParseKey(b); err == nil {
			t.Errorf("exponent %x accepted (E = %d)", e, k.Public.(*rsa.PublicKey).E)
		}
	}
	b, _ := cbor.Marshal(map[int]any{1: KtyRSA, -1: n, -2: []byte{0x7f, 0xff, 0xff, 0xff}})
	if _, err := ParseKey(b); err != nil {
		t.Fatal(err)
	}
}

// Algorithm converted the alg header with int(v), so the unsigned
// integer 2^64-7 and, on 32-bit platforms, -7-2^32 read as ES256.
func TestSign1AlgorithmNoWrap(t *testing.T) {
	for _, v := range []any{uint64(1<<64 - 7), int64(-7 - 1<<32), int64(-7 + 1<<32)} {
		pr, _ := cbor.Marshal(map[any]any{1: v})
		var m map[any]any
		if err := cbor.Unmarshal(pr, &m); err != nil {
			t.Fatal(err)
		}
		if a := (&Sign1{Protected: m}).Algorithm(); a == ES256 {
			t.Errorf("alg %v read as ES256", v)
		}
	}
	if a := (&Sign1{Protected: map[any]any{uint64(1): int64(ES256)}}).Algorithm(); a != ES256 {
		t.Fatal(a)
	}
}
