package pkcs12_test

import (
	"fmt"
	"os"

	"git.radon.win/radon/radlib-go/crypto/pkcs12"
)

// Decode reads a .p12/.pfx bundle: the private key, its certificate and
// the rest of the chain.
func Example() {
	data, err := os.ReadFile("testdata/modern.p12")
	if err != nil {
		panic(err)
	}
	key, leaf, chain, err := pkcs12.Decode(data, "s3cret")
	if err != nil {
		panic(err)
	}
	fmt.Printf("%T %v %d\n", key, leaf != nil, len(chain))

	_, _, _, err = pkcs12.Decode(data, "wrong")
	fmt.Println(err == pkcs12.ErrIncorrectPassword)
	// Output:
	// *rsa.PrivateKey true 1
	// true
}
