package scrypt_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/crypto/scrypt"
)

// Key rejects cost parameters that are not valid before doing any work.
func ExampleKey_badParams() {
	// N must be a power of two greater than 1.
	_, err := scrypt.Key([]byte("password"), []byte("salt"), 1000, 8, 1, 32)
	fmt.Println(err)
	// Output: scrypt: N must be a power of two greater than 1
}
