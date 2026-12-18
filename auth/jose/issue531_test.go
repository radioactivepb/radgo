package jose

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"strings"
	"testing"
)

// Issue #531: Encrypt authenticated an empty, non-nil AAD as
// protected + ".", but MarshalJSON and FlattenedJSON left the empty
// "aad" member out, so the token could not be decrypted once it had been
// serialized. An empty AAD is now no AAD (RFC 7516 section 7.2.1).
func TestIssue531EmptyAADRoundTrip(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	opts := &DecryptOptions{KeyAlgorithms: []string{Direct}}
	for _, aad := range [][]byte{nil, {}, []byte("")[:0], []byte("x")} {
		j, err := Encrypt([]byte("hello"), &EncryptOptions{Encryption: A256GCM, AAD: aad}, Recipient{Algorithm: Direct, Key: key})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := j.Decrypt(key, opts); err != nil {
			t.Fatalf("AAD %q: in-memory decrypt: %v", aad, err)
		}
		for name, ser := range map[string]func() ([]byte, error){"general": j.MarshalJSON, "flattened": j.FlattenedJSON} {
			b, err := ser()
			if err != nil {
				t.Fatal(err)
			}
			if got, want := bytes.Contains(b, []byte(`"aad"`)), len(aad) > 0; got != want {
				t.Errorf("AAD %q, %s JSON: has an aad member = %v, want %v\n%s", aad, name, got, want, b)
			}
			p, err := ParseJWE(b)
			if err != nil {
				t.Fatal(err)
			}
			if pt, _, err := p.Decrypt(key, opts); err != nil || string(pt) != "hello" {
				t.Errorf("AAD %q, %s JSON round trip: %q, %v\n%s", aad, name, pt, err, b)
			}
		}
		// With no AAD the compact serialization is available too.
		if _, err := j.Compact(); (err == nil) != (len(aad) == 0) {
			t.Errorf("AAD %q: Compact error = %v", aad, err)
		}
	}
}

// A token from elsewhere that has "aad":"" and was authenticated with it
// (protected + ".") still decrypts, and still does after this package
// writes it again: the writer keeps the empty member of a parsed token.
func TestIssue531ParsedEmptyAADIsKept(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	b64 := base64.RawURLEncoding.EncodeToString
	protected := b64([]byte(`{"alg":"dir","enc":"A256GCM"}`))
	iv := bytes.Repeat([]byte{9}, 12)
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	sealed := gcm.Seal(nil, iv, []byte("hello"), []byte(protected+"."))
	ct, tag := sealed[:len(sealed)-16], sealed[len(sealed)-16:]
	token := `{"protected":"` + protected + `","aad":"","iv":"` + b64(iv) +
		`","ciphertext":"` + b64(ct) + `","tag":"` + b64(tag) + `"}`

	opts := &DecryptOptions{KeyAlgorithms: []string{Direct}}
	j, err := ParseJWE([]byte(token))
	if err != nil {
		t.Fatal(err)
	}
	if pt, _, err := j.Decrypt(key, opts); err != nil || string(pt) != "hello" {
		t.Fatalf("parsed token: %q, %v", pt, err)
	}
	for name, ser := range map[string]func() ([]byte, error){"general": j.MarshalJSON, "flattened": j.FlattenedJSON} {
		b, err := ser()
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), `"aad":""`) {
			t.Errorf("%s JSON dropped the empty aad member: %s", name, b)
		}
		p, err := ParseJWE(b)
		if err != nil {
			t.Fatal(err)
		}
		if pt, _, err := p.Decrypt(key, opts); err != nil || string(pt) != "hello" {
			t.Errorf("%s JSON round trip: %q, %v\n%s", name, pt, err, b)
		}
	}
}
