package jose

import (
	"bytes"
	"crypto"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
)

func mustKey(t *testing.T, s string) *Key {
	t.Helper()
	k, err := ParseKey([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// RFC 7638 section 3.1.
func TestThumbprintRFC7638(t *testing.T) {
	k := mustKey(t, `{"kty":"RSA","n":"0vx7agoebGcQSuuPiLJXZptN9nndrQmbXEps2aiAFbWhM78LhWx4cbbfAAtVT86zwu1RK7aPFFxuhDR1L6tSoc_BJECPebWKRXjBZCiFV4n3oknjhMstn64tZ_2W-5JsGY4Hc5n9yBXArwl93lqt7_RN5w6Cf0h4QyQ5v-65YGjQR0_FDW2QvzqY368QQMicAtaSqzs8KJZgnYb9c7d0zgdAZHzu6qMQvRL5hajrn1n91CbOpbISD08qNLyrdkt-bFTWhAI4vMQFh6WeZu0fM4lFd2NcRwr3XPksINHaQ-G_xBniIqbw0Ls1jF44-csFCur-kEgU8awapJzKnqDKgw","e":"AQAB","alg":"RS256","kid":"2011-04-29"}`)
	tp, err := k.Thumbprint(crypto.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	if got := b64Encode(tp); got != "NzbLsXh8uDCcd-6MNwXF4W_7noWXFZAfHkxZsRGC9Xs" {
		t.Fatalf("thumbprint %s", got)
	}
	// RFC 9278 section 3.
	if u, _ := k.ThumbprintURI(); u != "urn:ietf:params:oauth:jwk-thumbprint:sha-256:NzbLsXh8uDCcd-6MNwXF4W_7noWXFZAfHkxZsRGC9Xs" {
		t.Fatalf("uri %s", u)
	}
}

// RFC 8037 appendix A.
func TestRFC8037(t *testing.T) {
	priv := mustKey(t, `{"kty":"OKP","crv":"Ed25519","d":"nWGxne_9WmC6hEr0kuwsxERJxWl7MmkZcDusAxyuf2A","x":"11qYAYKxCrfVS_7TyWQHOg7hcvPapiMlrwIaaPcHURo"}`)
	tp, _ := priv.Thumbprint(crypto.SHA256)
	if got := b64Encode(tp); got != "kPrK_qmxVWaYVA9wwBF6Iuo3vVzz7TxHCTwXBygrS4k" {
		t.Fatalf("thumbprint %s", got)
	}
	tok, err := SignCompact([]byte("Example of Ed25519 signing"), EdDSA, priv, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := "eyJhbGciOiJFZERTQSJ9.RXhhbXBsZSBvZiBFZDI1NTE5IHNpZ25pbmc.hgyY0il_MGCjP0JzlnLWG1PPOt7-09PGcvMg3AIbQR6dWbhijcNR4ki4iylGjg5BhVsPt9g7sVvpAr_MuM0KAg"
	if tok != want {
		t.Fatalf("token %s", tok)
	}
	if _, _, err := VerifyCompact(tok, priv.Public(), EdDSA); err != nil {
		t.Fatal(err)
	}
	// A.6: ECDH-ES with X25519 (the key agreement and Concat KDF).
	bob := mustKey(t, `{"kty":"OKP","crv":"X25519","kid":"Bob","x":"3p7bfXt9wbTTW2HC7OQ1Nz-DQ8hbeGdNrfx-FG-IK08"}`)
	alicePriv, _ := hex.DecodeString("77076d0a7318a57d3c16c17251b26645df4c2f87ebc0992ab177fba51db92c2a")
	eph, _ := ecdh.X25519().NewPrivateKey(alicePriv)
	z, err := eph.ECDH(bob.Key.(*ecdh.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	if hex.EncodeToString(z) != "4a5d9d5ba4ce2de1728e3bf480350f25e07e21c947d19e3376f09b3c1e161742" {
		t.Fatalf("Z %x", z)
	}
}

// RFC 3394 section 4.
func TestAESKeyWrap(t *testing.T) {
	for _, v := range []struct{ kek, key, out string }{
		{"000102030405060708090A0B0C0D0E0F", "00112233445566778899AABBCCDDEEFF", "1FA68B0A8112B447AEF34BD8FB5A7B829D3E862371D2CFE5"},
		{"000102030405060708090A0B0C0D0E0F1011121314151617", "00112233445566778899AABBCCDDEEFF", "96778B25AE6CA435F92B5B97C050AED2468AB8A17AD84E5D"},
		{"000102030405060708090A0B0C0D0E0F101112131415161718191A1B1C1D1E1F", "00112233445566778899AABBCCDDEEFF0001020304050607", "A8F9BC1612C68B3FF6E6F4FBE30E71E4769C8B80A32CB8958CD5D17D6B254DA1"},
		{"000102030405060708090A0B0C0D0E0F101112131415161718191A1B1C1D1E1F", "00112233445566778899AABBCCDDEEFF000102030405060708090A0B0C0D0E0F", "28C9F404C4B810F4CBCCB35CFB87F8263F5786E2D80ED326CBC7F0E71A99F43BFB988B9B7A02DD21"},
	} {
		kek, _ := hex.DecodeString(v.kek)
		key, _ := hex.DecodeString(v.key)
		out, err := aesKeyWrap(kek, key)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.EqualFold(hex.EncodeToString(out), v.out) {
			t.Fatalf("wrap %x", out)
		}
		back, err := aesKeyUnwrap(kek, out)
		if err != nil || !bytes.Equal(back, key) {
			t.Fatalf("unwrap %x %v", back, err)
		}
		out[3] ^= 1
		if _, err := aesKeyUnwrap(kek, out); err == nil {
			t.Fatal("tampered unwrap succeeded")
		}
	}
}

func TestJWKRoundTrip(t *testing.T) {
	for _, name := range []string{"3_1.ec_public_key.json", "3_2.ec_private_key.json", "3_3.rsa_public_key.json", "3_4.rsa_private_key.json", "3_5.symmetric_key_mac_computation.json", "3_6.symmetric_key_encryption.json"} {
		raw := readTestdata(t, "cookbook/jwk/"+name)
		k, err := ParseKey(raw)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		out, err := json.Marshal(k)
		if err != nil {
			t.Fatal(err)
		}
		var a, b map[string]any
		json.Unmarshal(raw, &a)
		json.Unmarshal(out, &b)
		if len(a) != len(b) {
			t.Fatalf("%s: members %v vs %v", name, a, b)
		}
		for n, v := range a {
			if b[n] != v {
				t.Fatalf("%s: %s = %v, want %v", name, n, b[n], v)
			}
		}
	}
}

func TestBadKeys(t *testing.T) {
	for _, s := range []string{
		`{"kty":"EC","crv":"P-256","x":"AAAA","y":"AAAA"}`,
		`{"kty":"EC","crv":"P-256","x":"f83OJ3D2xF1Bg8vub9tLe1gHMzV76e8Tus9uPHvRVEU","y":"x_FEzRu9m36HLN_tue659LNpXW6pCyStikYjKIWI5a1"}`,
		`{"kty":"EC","crv":"P-256","x":"f83OJ3D2xF1Bg8vub9tLe1gHMzV76e8Tus9uPHvRVEU","y":"x_FEzRu9m36HLN_tue659LNpXW6pCyStikYjKIWI5a0","x":"f83OJ3D2xF1Bg8vub9tLe1gHMzV76e8Tus9uPHvRVEU"}`,
		`{"kty":"oct","k":""}`,
		`{"kty":"oct","k":"AAA="}`,
		`{"kty":"RSA","n":"AQAB","e":"AA"}`,
		`{"kty":"OKP","crv":"Ed25519","x":"AAAA"}`,
		`{"kty":"OKP","crv":"Ed448","x":"AAAA"}`,
		`{"crv":"P-256"}`,
		`[]`,
		`{"kty":"oct","k":"AAAA"} x`,
	} {
		if _, err := ParseKey([]byte(s)); err == nil {
			t.Errorf("accepted %s", s)
		}
	}
	// A JWK set skips what it cannot use.
	ks, skipped, err := ParseKeySet([]byte(`{"keys":[{"kty":"OKP","crv":"Ed448","x":"AAAA"},{"kty":"oct","k":"AAAA"},{"kty":"weird"}]}`))
	if err != nil || len(ks.Keys) != 1 || skipped != 2 {
		t.Fatalf("set %v %d %v", ks, skipped, err)
	}
}

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	b, err := readFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func genKeys(t *testing.T) map[string]any {
	t.Helper()
	rk, _ := rsa.GenerateKey(rand.Reader, 2048)
	e256, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	e384, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	e521, _ := ecdsa.GenerateKey(elliptic.P521(), rand.Reader)
	_, ed, _ := ed25519.GenerateKey(rand.Reader)
	x, _ := ecdh.X25519().GenerateKey(rand.Reader)
	hk := make([]byte, 64)
	rand.Read(hk)
	return map[string]any{"rsa": rk, "p256": e256, "p384": e384, "p521": e521, "ed": ed, "x25519": x, "hmac": hk}
}

func TestSignVerifyAll(t *testing.T) {
	keys := genKeys(t)
	for alg, kn := range map[string]string{
		HS256: "hmac", HS384: "hmac", HS512: "hmac", RS256: "rsa", RS384: "rsa", RS512: "rsa",
		PS256: "rsa", PS384: "rsa", PS512: "rsa", ES256: "p256", ES384: "p384", ES512: "p521",
		EdDSA: "ed", Ed25519: "ed",
	} {
		k := keys[kn]
		tok, err := SignCompact([]byte("hello"), alg, k, &Header{Type: "JWT"})
		if err != nil {
			t.Fatalf("%s: %v", alg, err)
		}
		vk := k
		if s, ok := k.(crypto.Signer); ok {
			vk = s.Public()
		}
		p, h, err := VerifyCompact(tok, vk, alg)
		if err != nil || string(p) != "hello" || h.Type != "JWT" {
			t.Fatalf("%s: %v", alg, err)
		}
		// Wrong algorithm list.
		other := HS256
		if alg == HS256 {
			other = HS384
		}
		if _, _, err := VerifyCompact(tok, vk, other); err == nil {
			t.Fatalf("%s verified under %s", alg, other)
		}
		// JWK-wrapped public key in a set.
		jk, _ := NewKey(vk)
		jk.KeyID = "k1"
		set := &KeySet{Keys: []*Key{{Key: []byte("unrelated-unrelated-unrelated-unrelated")}, jk}}
		if _, _, err := VerifyCompact(tok, set, alg); err != nil {
			t.Fatalf("%s via set: %v", alg, err)
		}
	}
}

func TestAlgorithmConfusion(t *testing.T) {
	keys := genKeys(t)
	rk := keys["rsa"].(*rsa.PrivateKey)
	pubJWK, _ := NewKey(&rk.PublicKey)
	pubJSON, _ := json.Marshal(pubJWK)
	// HS256 "signed" with the public key's JSON as the HMAC secret must
	// not verify against the RSA public key.
	tok, err := SignCompact([]byte("x"), HS256, pubJSON, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := VerifyCompact(tok, pubJWK, HS256, RS256); err == nil {
		t.Fatal("HS256 verified with an RSA key")
	}
	// alg none is never accepted.
	none := b64Encode([]byte(`{"alg":"none"}`)) + "." + b64Encode([]byte("x")) + "."
	if _, _, err := VerifyCompact(none, pubJWK, "none", RS256); err == nil {
		t.Fatal("alg none verified")
	}
	// Duplicate header members are rejected.
	dup := b64Encode([]byte(`{"alg":"HS256","alg":"none"}`)) + "." + b64Encode([]byte("x")) + ".AAAA"
	if _, err := ParseJWS([]byte(dup)); err == nil {
		t.Fatal("duplicate member accepted")
	}
	// Unknown crit.
	j, _ := Sign([]byte("x"), nil, Signer{Algorithm: HS256, Key: keys["hmac"], Protected: &Header{Critical: []string{"exp"}, Extra: map[string]json.RawMessage{"exp": json.RawMessage("1")}}})
	c, _ := j.Compact()
	if _, _, err := VerifyCompact(c, keys["hmac"], HS256); err == nil {
		t.Fatal("unknown crit accepted")
	}
	pj, _ := ParseJWS([]byte(c))
	if _, _, err := pj.Verify(keys["hmac"], &VerifyOptions{Algorithms: []string{HS256}, Critical: []string{"exp"}}); err != nil {
		t.Fatal(err)
	}
	// Short HMAC keys and small RSA keys.
	if _, err := SignCompact([]byte("x"), HS256, []byte("short"), nil); err == nil {
		t.Fatal("short HMAC key accepted")
	}
	small, _ := rsa.GenerateKey(rand.Reader, 1024)
	if _, err := SignCompact([]byte("x"), RS256, small, nil); err == nil {
		t.Fatal("1024-bit RSA accepted")
	}
	// A key's own alg restricts it.
	jk, _ := NewKey(keys["hmac"])
	jk.Algorithm = HS512
	if _, err := SignCompact([]byte("x"), HS256, jk, nil); err == nil {
		t.Fatal("key alg ignored")
	}
}

func TestUnencodedDetached(t *testing.T) {
	k := make([]byte, 32)
	j, err := Sign([]byte("$.02"), &SignOptions{Unencoded: true}, Signer{Algorithm: HS256, Key: k})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := j.Compact(); err == nil {
		t.Fatal("compact with '.' in an unencoded payload")
	}
	fj, _ := j.FlattenedJSON()
	pj, err := ParseJWS(fj)
	if err != nil {
		t.Fatal(err)
	}
	if p, _, err := pj.Verify(k, &VerifyOptions{Algorithms: []string{HS256}}); err != nil || string(p) != "$.02" {
		t.Fatal(p, err)
	}
	d, _ := Sign([]byte("detached body"), &SignOptions{Detached: true}, Signer{Algorithm: HS256, Key: k})
	c, _ := d.Compact()
	if strings.Count(c, "..") != 1 {
		t.Fatalf("detached compact %s", c)
	}
	pd, _ := ParseJWS([]byte(c))
	if _, _, err := pd.Verify(k, &VerifyOptions{Algorithms: []string{HS256}, Payload: []byte("detached body")}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := pd.Verify(k, &VerifyOptions{Algorithms: []string{HS256}, Payload: []byte("other")}); err == nil {
		t.Fatal("wrong detached payload verified")
	}
}

func TestEncryptDecryptAll(t *testing.T) {
	keys := genKeys(t)
	rk := keys["rsa"].(*rsa.PrivateKey)
	k16, k24, k32 := make([]byte, 16), make([]byte, 24), make([]byte, 32)
	rand.Read(k16)
	type rc struct {
		enc, dec any
	}
	algs := map[string]rc{
		RSA1_5: {&rk.PublicKey, rk}, RSA_OAEP: {&rk.PublicKey, rk}, RSA_OAEP_256: {&rk.PublicKey, rk},
		RSA_OAEP_384: {&rk.PublicKey, rk}, RSA_OAEP_512: {&rk.PublicKey, rk},
		A128KW: {k16, k16}, A192KW: {k24, k24}, A256KW: {k32, k32},
		A128GCMKW: {k16, k16}, A192GCMKW: {k24, k24}, A256GCMKW: {k32, k32},
		PBES2_HS256_A128: {"hunter2", "hunter2"}, PBES2_HS384_A192: {[]byte("pw"), []byte("pw")}, PBES2_HS512_A256: {"pw", "pw"},
	}
	for _, kn := range []string{"p256", "p384", "p521", "x25519"} {
		k := keys[kn]
		var pub any
		switch p := k.(type) {
		case *ecdsa.PrivateKey:
			pub = &p.PublicKey
		case *ecdh.PrivateKey:
			pub = p.PublicKey()
		}
		for _, a := range []string{ECDH_ES, ECDH_ES_A128KW, ECDH_ES_A192KW, ECDH_ES_A256KW} {
			algs[a+"/"+kn] = rc{pub, k}
		}
	}
	for _, enc := range []string{A128CBC_HS256, A192CBC_HS384, A256CBC_HS512, A128GCM, A192GCM, A256GCM} {
		for name, r := range algs {
			alg, _, _ := strings.Cut(name, "/")
			j, err := Encrypt([]byte("secret message"), &EncryptOptions{Encryption: enc, Compress: true}, Recipient{Algorithm: alg, Key: r.enc, PBES2Count: 1000})
			if err != nil {
				t.Fatalf("%s %s: %v", name, enc, err)
			}
			c, err := j.Compact()
			if err != nil {
				t.Fatal(err)
			}
			pt, h, err := DecryptCompact(c, r.dec, &DecryptOptions{KeyAlgorithms: []string{alg}})
			if err != nil || string(pt) != "secret message" || h.Encryption != enc {
				t.Fatalf("%s %s: %q %v", name, enc, pt, err)
			}
		}
	}
	// dir
	cek := make([]byte, 32)
	c, err := EncryptCompact([]byte("d"), Direct, A256GCM, cek, nil)
	if err != nil {
		t.Fatal(err)
	}
	if pt, _, err := DecryptCompact(c, cek, &DecryptOptions{KeyAlgorithms: []string{Direct}}); err != nil || string(pt) != "d" {
		t.Fatal(err)
	}
	// Multiple recipients with AAD in the JSON serialization.
	j, err := Encrypt([]byte("to all"), &EncryptOptions{Encryption: A128GCM, AAD: []byte("extra")},
		Recipient{Algorithm: RSA_OAEP_256, Key: &rk.PublicKey, Header: &Header{KeyID: "r"}},
		Recipient{Algorithm: A128KW, Key: k16, Header: &Header{KeyID: "s"}},
		Recipient{Algorithm: ECDH_ES_A128KW, Key: &keys["p256"].(*ecdsa.PrivateKey).PublicKey, Header: &Header{KeyID: "e"}})
	if err != nil {
		t.Fatal(err)
	}
	js, _ := json.Marshal(j)
	pj, err := ParseJWE(js)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []any{rk, k16, keys["p256"]} {
		if pt, _, err := pj.Decrypt(k, &DecryptOptions{KeyAlgorithms: []string{RSA_OAEP_256, A128KW, ECDH_ES_A128KW}}); err != nil || string(pt) != "to all" {
			t.Fatalf("%T: %v", k, err)
		}
	}
	if _, err := Encrypt([]byte("x"), &EncryptOptions{Encryption: A128GCM}, Recipient{Algorithm: Direct, Key: k16, Header: &Header{}}, Recipient{Algorithm: A128KW, Key: k16, Header: &Header{}}); err == nil {
		t.Fatal("dir with two recipients")
	}
}

func TestDecryptLimits(t *testing.T) {
	// A huge p2c is refused before any work.
	c, err := EncryptCompact([]byte("x"), PBES2_HS256_A128, A128GCM, "pw", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := DecryptCompact(c, "pw", &DecryptOptions{KeyAlgorithms: []string{PBES2_HS256_A128}, MaxPBES2Count: 1000}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("p2c over the limit: %v, want ErrTooLarge", err)
	}
	// Decompression bomb.
	k := make([]byte, 16)
	big := bytes.Repeat([]byte{'a'}, 2<<20)
	j, _ := Encrypt(big, &EncryptOptions{Encryption: A128GCM, Compress: true}, Recipient{Algorithm: A128KW, Key: k})
	c, _ = j.Compact()
	if len(c) > 20000 {
		t.Fatalf("compressed token is %d bytes", len(c))
	}
	if _, _, err := DecryptCompact(c, k, &DecryptOptions{KeyAlgorithms: []string{A128KW}, MaxDecompressed: 1 << 20}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversized plaintext: %v, want ErrTooLarge", err)
	}
	if pt, _, err := DecryptCompact(c, k, &DecryptOptions{KeyAlgorithms: []string{A128KW}}); err != nil || len(pt) != len(big) {
		t.Fatal(err)
	}
	// Not in the allowed list.
	if _, _, err := DecryptCompact(c, k, &DecryptOptions{KeyAlgorithms: []string{A256KW}}); err == nil {
		t.Fatal("unlisted algorithm accepted")
	}
	if _, _, err := DecryptCompact(c, k, &DecryptOptions{KeyAlgorithms: []string{A128KW}, ContentEncryption: []string{A256GCM}}); err == nil {
		t.Fatal("unlisted enc accepted")
	}
}

var readFile = os.ReadFile

// Several recipients without per-recipient headers used to dereference a
// nil Header.
func TestEncryptManyRecipientsNoHeaders(t *testing.T) {
	k1, k2 := bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32)
	j, err := Encrypt([]byte("hi"), &EncryptOptions{Encryption: A256GCM},
		Recipient{Algorithm: A256KW, Key: k1}, Recipient{Algorithm: A256KW, Key: k2})
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	p, err := ParseJWE(b)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range [][]byte{k1, k2} {
		pt, _, err := p.Decrypt(k, &DecryptOptions{KeyAlgorithms: []string{A256KW}})
		if err != nil || string(pt) != "hi" {
			t.Fatalf("%q %v", pt, err)
		}
	}
}

// A symmetric key in the "jwk" header would publish the secret; it is an
// error, not a nil dereference.
func TestHeaderJWKSymmetric(t *testing.T) {
	k, _ := NewKey(bytes.Repeat([]byte{7}, 32))
	if _, err := SignCompact([]byte("x"), HS256, k, &Header{JWK: k}); err == nil {
		t.Fatal("symmetric key accepted as header jwk")
	}
}

func TestEncryptNilOptions(t *testing.T) {
	k := make([]byte, 16)
	if _, err := Encrypt([]byte("x"), nil, Recipient{Algorithm: A128KW, Key: k}); err == nil {
		t.Fatal("nil EncryptOptions accepted")
	}
	opts := &EncryptOptions{Encryption: A128GCM}
	if _, err := Encrypt([]byte("x"), opts, Recipient{Algorithm: A128KW, Key: k}); err != nil {
		t.Fatal(err)
	}
	if opts.Encryption != A128GCM || opts.Compress || opts.Protected != nil || opts.Unprotected != nil || opts.AAD != nil || opts.Rand != nil || opts.hooks != nil {
		t.Fatalf("Encrypt modified opts: %+v", *opts)
	}
}
