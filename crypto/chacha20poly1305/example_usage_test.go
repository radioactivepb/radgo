package chacha20poly1305_test

import (
	"bytes"
	"fmt"

	"git.radon.win/radon/radlib-go/v2/crypto/chacha20poly1305"
)

// XORKeyStream encrypts and decrypts in place. It does not authenticate
// the data, so use New unless you are building a protocol on the raw
// stream.
func ExampleXORKeyStream() {
	key := bytes.Repeat([]byte{1}, chacha20poly1305.KeySize)
	nonce := make([]byte, chacha20poly1305.NonceSize)
	msg := []byte("stream cipher")
	buf := make([]byte, len(msg))

	chacha20poly1305.XORKeyStream(buf, msg, key, nonce, 0)
	fmt.Println(bytes.Equal(buf, msg))

	// The same key, nonce and counter undo the first call.
	chacha20poly1305.XORKeyStream(buf, buf, key, nonce, 0)
	fmt.Println(string(buf))
	// Output:
	// false
	// stream cipher
}
