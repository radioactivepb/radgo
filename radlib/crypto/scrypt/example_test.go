package scrypt_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/crypto/scrypt"
)

func ExampleKey() {
	// Derive a 32-byte encryption key from a password. Store the salt
	// (random, per password) and the parameters alongside the data.
	salt := []byte("use crypto/rand for a real salt")
	key, err := scrypt.Key([]byte("correct horse battery staple"), salt, 1<<15, 8, 1, 32)
	if err != nil {
		panic(err)
	}
	fmt.Println(len(key))
	// Output: 32
}
