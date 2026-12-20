package jose_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"git.radon.win/radon/radlib-go/v2/auth/jose"
)

func Example_signAndVerify() {
	priv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	key, _ := jose.NewKey(priv)
	key.KeyID = "2026-12"

	token, err := jose.SignCompact([]byte(`{"hello":"world"}`), jose.ES256, key, nil)
	if err != nil {
		log.Fatal(err)
	}

	// Publish only the public half, as a JWK Set.
	set := &jose.KeySet{Keys: []*jose.Key{key.Public()}}

	// The verifier names the algorithms it accepts; the key is found by kid.
	payload, header, err := jose.VerifyCompact(token, set, jose.ES256)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(string(payload), header.KeyID)
	// Output: {"hello":"world"} 2026-12
}

func Example_encrypt() {
	recipient, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)

	token, err := jose.EncryptCompact([]byte("meet at noon"), jose.ECDH_ES_A256KW, jose.A256GCM, &recipient.PublicKey, nil)
	if err != nil {
		log.Fatal(err)
	}

	plaintext, _, err := jose.DecryptCompact(token, recipient, &jose.DecryptOptions{
		KeyAlgorithms: []string{jose.ECDH_ES_A256KW},
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(string(plaintext))
	// Output: meet at noon
}

func ExampleEncrypt() {
	kek := make([]byte, 16) // a shared AES key-wrapping key
	rand.Read(kek)
	recipient, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)

	// Two recipients, so the JWE uses the general JSON serialization.
	j, err := jose.Encrypt([]byte("meet at noon"), &jose.EncryptOptions{Encryption: jose.A256GCM},
		jose.Recipient{Algorithm: jose.A128KW, Key: kek, Header: &jose.Header{KeyID: "kek"}},
		jose.Recipient{Algorithm: jose.ECDH_ES_A256KW, Key: &recipient.PublicKey, Header: &jose.Header{KeyID: "ec"}})
	if err != nil {
		log.Fatal(err)
	}
	data, err := json.Marshal(j)
	if err != nil {
		log.Fatal(err)
	}

	parsed, err := jose.ParseJWE(data)
	if err != nil {
		log.Fatal(err)
	}
	plaintext, _, err := parsed.Decrypt(recipient, &jose.DecryptOptions{
		KeyAlgorithms: []string{jose.ECDH_ES_A256KW},
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(string(plaintext))
	// Output: meet at noon
}

func ExampleParseKeySet() {
	data := []byte(`{"keys":[
		{"kty":"EC","crv":"P-256","kid":"a","x":"f83OJ3D2xF1Bg8vub9tLe1gHMzV76e8Tus9uPHvRVEU","y":"x_FEzRu9m36HLN_tue659LNpXW6pCyStikYjKIWI5a0"},
		{"kty":"OKP","crv":"Ed448","kid":"unsupported","x":"AAAA"}]}`)
	set, skipped, err := jose.ParseKeySet(data)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(len(set.Keys), "usable,", skipped, "skipped")
	k := set.LookupKeyID("a")[0]
	tp, _ := k.ThumbprintURI()
	fmt.Println(tp)
	out, _ := json.Marshal(k)
	fmt.Println(len(out) > 0)
	// Output:
	// 1 usable, 1 skipped
	// urn:ietf:params:oauth:jwk-thumbprint:sha-256:oKIywvGUpTVTyxMQ3bwIIeQUudfr_CkLMjCE19ECD-U
	// true
}

func ExampleVerifyCompactContext() {
	priv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	key, _ := jose.NewKey(priv)
	key.KeyID = "k1"
	token, err := jose.SignCompact([]byte("hi"), jose.ES256, key, nil)
	if err != nil {
		log.Fatal(err)
	}

	// A key lookup that may block (a JWKS fetch, a database) takes the
	// context of the call, so a deadline bounds it.
	lookup := jose.KeyFuncContext(func(ctx context.Context, h *jose.Header) (any, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return &jose.KeySet{Keys: []*jose.Key{key.Public()}}, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	payload, _, err := jose.VerifyCompactContext(ctx, token, lookup, jose.ES256)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(string(payload))
	// Output: hi
}
