package chacha20poly1305_test

import (
	"bytes"
	"fmt"

	"git.radon.win/radon/radlib-go/v2/crypto/chacha20poly1305"
)

// New returns a standard crypto/cipher AEAD (RFC 8439). Never reuse a
// nonce with the same key.
func Example() {
	key := bytes.Repeat([]byte{7}, chacha20poly1305.KeySize)
	aead, err := chacha20poly1305.New(key)
	if err != nil {
		panic(err)
	}
	nonce := make([]byte, chacha20poly1305.NonceSize) // use a counter or crypto/rand
	sealed := aead.Seal(nil, nonce, []byte("attack at dawn"), []byte("header"))
	fmt.Println(len(sealed) == 14+chacha20poly1305.Overhead)

	plain, err := aead.Open(nil, nonce, sealed, []byte("header"))
	fmt.Println(string(plain), err)
	_, err = aead.Open(nil, nonce, sealed, []byte("other header"))
	fmt.Println(err != nil)
	// Output:
	// true
	// attack at dawn <nil>
	// true
}
