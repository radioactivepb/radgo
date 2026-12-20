package jose

import (
	"bytes"
	"crypto/ecdh"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The RFC 7520 "JOSE Cookbook" examples (github.com/ietf-jose/cookbook,
// public domain), plus its RFC 7797 and CFRG curve examples.

type cookbook struct {
	Title        string `json:"title"`
	Reproducible bool   `json:"reproducible"`
	Input        struct {
		Payload   string          `json:"payload"`
		Plaintext string          `json:"plaintext"`
		Key       json.RawMessage `json:"key"`
		Pwd       string          `json:"pwd"`
		Alg       json.RawMessage `json:"alg"`
		Enc       string          `json:"enc"`
		AAD       string          `json:"aad"`
		Zip       string          `json:"zip"`
	} `json:"input"`
	Generated struct {
		CEK string `json:"cek"`
		IV  string `json:"iv"`
	} `json:"generated"`
	Signing           json.RawMessage `json:"signing"`
	EncryptingKey     json.RawMessage `json:"encrypting_key"`
	EncryptingContent struct {
		ProtectedB64 string `json:"protected_b64u"`
		Ciphertext   string `json:"ciphertext"`
		Tag          string `json:"tag"`
	} `json:"encrypting_content"`
	Output struct {
		Compact  string          `json:"compact"`
		JSON     json.RawMessage `json:"json"`
		JSONFlat json.RawMessage `json:"json_flat"`
	} `json:"output"`
}

func loadCookbook(t *testing.T, pattern string) map[string]cookbook {
	files, err := filepath.Glob(filepath.Join("testdata/cookbook", pattern))
	if err != nil || len(files) == 0 {
		t.Fatalf("no cookbook files for %s", pattern)
	}
	out := map[string]cookbook{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var c cookbook
		if err := json.Unmarshal(b, &c); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		out[filepath.Base(f)] = c
	}
	return out
}

func cookbookKeys(t *testing.T, raw json.RawMessage) *KeySet {
	t.Helper()
	ks := &KeySet{}
	if len(raw) > 0 && raw[0] == '[' {
		var list []json.RawMessage
		json.Unmarshal(raw, &list)
		for _, r := range list {
			k, err := ParseKey(r)
			if err != nil {
				t.Fatalf("key: %v", err)
			}
			ks.Keys = append(ks.Keys, k)
		}
		return ks
	}
	k, err := ParseKey(raw)
	if err != nil {
		t.Fatalf("key: %v", err)
	}
	ks.Keys = []*Key{k}
	return ks
}

func algList(raw json.RawMessage) []string {
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return []string{one}
	}
	var many []string
	json.Unmarshal(raw, &many)
	return many
}

func TestCookbookJWS(t *testing.T) {
	for _, pat := range []string{"jws/*.json", "curve25519/jws.json", "rfc7797/*.json"} {
		for name, c := range loadCookbook(t, pat) {
			t.Run(name, func(t *testing.T) {
				if name == "4.2.hmac-sha2_b64_false.json" {
					// Its protected header has "b64": false but no "crit",
					// which RFC 7797 section 6 requires; check that it is
					// rejected for that reason.
					j, err := ParseJWS(c.Output.JSONFlat)
					if err != nil {
						t.Fatal(err)
					}
					if _, _, err := j.Verify(cookbookKeys(t, c.Input.Key), &VerifyOptions{Algorithms: []string{HS256}}); err == nil || !strings.Contains(err.Error(), "crit") {
						t.Fatalf("got %v, want a crit error", err)
					}
					return
				}
				keys := cookbookKeys(t, c.Input.Key)
				algs := algList(c.Input.Alg)
				payload := []byte(c.Input.Payload)
				detached := strings.Contains(name, "detached")
				opts := &VerifyOptions{Algorithms: algs}
				if detached {
					opts.Payload = payload
				}
				var forms [][]byte
				if c.Output.Compact != "" {
					forms = append(forms, []byte(c.Output.Compact))
				}
				if c.Output.JSON != nil {
					forms = append(forms, c.Output.JSON)
				}
				if c.Output.JSONFlat != nil {
					forms = append(forms, c.Output.JSONFlat)
				}
				for _, f := range forms {
					j, err := ParseJWS(f)
					if err != nil {
						t.Fatalf("parse %.40s: %v", f, err)
					}
					got, _, err := j.Verify(keys, opts)
					if err != nil {
						t.Fatalf("verify %.40s: %v", f, err)
					}
					if !bytes.Equal(got, payload) {
						t.Fatalf("payload %q", got)
					}
					// Every signature verifies on its own.
					for i := range j.Signatures {
						one := &JWS{payload: j.payload, encoded: j.encoded, detached: j.detached, Signatures: j.Signatures[i : i+1]}
						if _, _, err := one.Verify(keys, opts); err != nil {
							t.Errorf("signature %d: %v", i, err)
						}
					}
					// Re-serialize and verify again.
					out, err := j.MarshalJSON()
					if err != nil {
						t.Fatal(err)
					}
					j2, err := ParseJWS(out)
					if err != nil {
						t.Fatal(err)
					}
					if _, _, err := j2.Verify(keys, opts); err != nil {
						t.Fatalf("round trip: %v", err)
					}
					// A flipped payload byte fails.
					if !detached && len(j.payload) > 0 {
						bad := &JWS{payload: append([]byte{j.payload[0] ^ 1}, j.payload[1:]...), encoded: j.encoded, Signatures: j.Signatures}
						if _, _, err := bad.Verify(keys, opts); err == nil {
							t.Fatal("tampered payload verified")
						}
					}
				}
				// Deterministic algorithms reproduce the signature exactly.
				if c.Reproducible && len(algs) == 1 {
					var sg struct {
						ProtectedB64 string `json:"protected_b64u"`
						Sig          string `json:"sig"`
					}
					json.Unmarshal(c.Signing, &sg)
					if pj, err := b64Decode(sg.ProtectedB64); err != nil || !json.Valid(pj) {
						// hmac-sha2_b64_false.json's signing section has a
						// broken header; its output is checked above.
						return
					}
					unencoded := strings.Contains(name, "b64_false")
					j := &JWS{payload: payload, encoded: !unencoded}
					if err := j.addSignature(sg.ProtectedB64, nil, keys.Keys[0], nil); err != nil {
						t.Fatal(err)
					}
					if got := b64Encode(j.Signatures[0].sig); got != sg.Sig {
						t.Fatalf("signature\n got %s\nwant %s", got, sg.Sig)
					}
				}
			})
		}
	}
}

func TestCookbookJWE(t *testing.T) {
	for _, pat := range []string{"jwe/*.json", "curve25519/ecdh-es.json"} {
		for name, c := range loadCookbook(t, pat) {
			t.Run(name, func(t *testing.T) {
				var key any
				if c.Input.Pwd != "" {
					key = []byte(c.Input.Pwd)
				} else {
					key = cookbookKeys(t, c.Input.Key)
				}
				algs := algList(c.Input.Alg)
				opts := &DecryptOptions{KeyAlgorithms: algs}
				var forms [][]byte
				if c.Output.Compact != "" {
					forms = append(forms, []byte(c.Output.Compact))
				}
				if c.Output.JSON != nil {
					forms = append(forms, c.Output.JSON)
				}
				if c.Output.JSONFlat != nil {
					forms = append(forms, c.Output.JSONFlat)
				}
				for _, f := range forms {
					j, err := ParseJWE(f)
					if err != nil {
						t.Fatalf("parse %.40s: %v", f, err)
					}
					n := len(j.Recipients)
					if ks, ok := key.(*KeySet); ok && len(ks.Keys) == n && n > 1 {
						// Each recipient with its own key.
						for i, k := range ks.Keys {
							pt, _, err := j.Decrypt(k, &DecryptOptions{KeyAlgorithms: []string{algs[i]}})
							if err != nil {
								t.Fatalf("recipient %d: %v", i, err)
							}
							if string(pt) != c.Input.Plaintext {
								t.Fatalf("plaintext %q", pt)
							}
						}
					}
					pt, _, err := j.Decrypt(key, opts)
					if err != nil {
						t.Fatalf("decrypt %.40s: %v", f, err)
					}
					if string(pt) != c.Input.Plaintext {
						t.Fatalf("plaintext %q", pt)
					}
					out, err := j.MarshalJSON()
					if err != nil {
						t.Fatal(err)
					}
					j2, err := ParseJWE(out)
					if err != nil {
						t.Fatal(err)
					}
					if _, _, err := j2.Decrypt(key, opts); err != nil {
						t.Fatalf("round trip: %v", err)
					}
					j2.tag[0] ^= 1
					if _, _, err := j2.Decrypt(key, opts); err == nil {
						t.Fatal("tampered tag decrypted")
					}
				}
				reproduceJWE(t, name, c, key)
			})
		}
	}
}

// reproduceJWE re-encrypts with the cookbook's fixed CEK, IV, salt and
// ephemeral key and compares the compact output, for algorithms without
// randomness of their own (all but RSA).
func reproduceJWE(t *testing.T, name string, c cookbook, key any) {
	if c.Output.Compact == "" || c.Input.AAD != "" {
		return
	}
	alg := algList(c.Input.Alg)[0]
	if strings.HasPrefix(alg, "RSA") {
		return
	}
	var ek struct {
		Salt  string          `json:"salt"`
		Count int             `json:"iteration_count"`
		IV    string          `json:"iv"`
		EPK   json.RawMessage `json:"epk"`
		CEK   string          `json:"cek"`
	}
	json.Unmarshal(c.EncryptingKey, &ek)
	pj, _ := b64Decode(c.EncryptingContent.ProtectedB64)
	h := &encHooks{protectedJS: pj}
	h.cek, _ = b64Decode(c.Generated.CEK)
	h.iv, _ = b64Decode(c.Generated.IV)
	if ek.Salt != "" {
		h.p2s, _ = b64Decode(ek.Salt)
	}
	if ek.IV != "" {
		h.gcmkwIV, _ = b64Decode(ek.IV)
	}
	if ek.EPK != nil && name != "ecdh-es.json" {
		// ecdh-es.json's ephemeral "d" does not match its "x" (the file
		// says it is not reproducible); RFC 8037's vector covers X25519.
		k, err := ParseKey(ek.EPK)

		if err != nil {
			t.Fatal(err)
		}
		switch p := k.Key.(type) {
		case *ecdh.PrivateKey:
			h.epk = p
		default:
			e, err := toECDHPrivate(p)
			if err != nil {
				t.Fatal(err)
			}
			h.epk = e
		}
	}
	if ek.EPK != nil && h.epk == nil {
		return
	}
	rk := key
	if ks, ok := key.(*KeySet); ok {
		rk = ks.Keys[0].Public()
		if rk.(*Key) == nil {
			rk = ks.Keys[0]
		}
	}
	r := Recipient{Algorithm: alg, Key: rk, PBES2Count: ek.Count}
	j, err := Encrypt([]byte(c.Input.Plaintext), &EncryptOptions{Encryption: c.Input.Enc, Compress: c.Input.Zip == "DEF", hooks: h}, r)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	got, err := j.Compact()
	if err != nil {
		t.Fatal(err)
	}
	if c.Input.Zip == "DEF" {
		// Our deflate output differs from the cookbook's zlib; check the
		// rest by decrypting instead.
		if _, _, err := j.Decrypt(key, &DecryptOptions{KeyAlgorithms: []string{alg}}); err != nil {
			t.Fatal(err)
		}
		return
	}
	if got != c.Output.Compact {
		t.Fatalf("compact\n got %s\nwant %s", got, c.Output.Compact)
	}
}
