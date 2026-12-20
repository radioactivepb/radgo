package pkcs12_test

import (
	"errors"
	"fmt"
	"os"

	"git.radon.win/radon/radgo/radlib/crypto/pkcs12"
)

// DecodeChain reads a .p12/.pfx bundle: the private key, its certificate
// and the rest of the chain. Decode reads only files with no CA
// certificates.
func Example() {
	data, err := os.ReadFile("testdata/modern.p12")
	if err != nil {
		panic(err)
	}
	key, leaf, caCerts, err := pkcs12.DecodeChain(data, "s3cret")
	if err != nil {
		panic(err)
	}
	fmt.Printf("%T %v %d\n", key, leaf != nil, len(caCerts))

	_, _, err = pkcs12.Decode(data, "wrong")
	fmt.Println(err == pkcs12.ErrIncorrectPassword)
	// Output:
	// *rsa.PrivateKey true 1
	// true
}

// Decode reads a file that holds only a key and its certificate. A file
// that also holds CA certificates needs DecodeChain.
func ExampleDecode() {
	data, err := os.ReadFile("testdata/legacy.p12")
	if err != nil {
		panic(err)
	}
	key, cert, err := pkcs12.Decode(data, "s3cret")
	if err != nil {
		panic(err)
	}
	fmt.Printf("%T %v\n", key, cert != nil)

	data, err = os.ReadFile("testdata/modern.p12") // has a CA certificate
	if err != nil {
		panic(err)
	}
	_, _, err = pkcs12.Decode(data, "s3cret")
	fmt.Println(errors.Is(err, pkcs12.ErrExtraCertificates))
	// Output:
	// *rsa.PrivateKey true
	// true
}

// DecodeChainWith with AllowNoMAC reads a file that has no MAC, which
// Decode rejects. Only do this for files from a trusted source.
func ExampleDecodeChainWith() {
	data, err := os.ReadFile("testdata/nomac.p12")
	if err != nil {
		panic(err)
	}
	_, _, err = pkcs12.Decode(data, "s3cret")
	fmt.Println(errors.Is(err, pkcs12.ErrNoMAC))

	key, leaf, _, err := pkcs12.DecodeChainWith(data, "s3cret", &pkcs12.DecodeOptions{AllowNoMAC: true})
	if err != nil {
		panic(err)
	}
	fmt.Printf("%T %s\n", key, leaf.Subject.CommonName)
	// Output:
	// true
	// *ecdsa.PrivateKey nomac
}
