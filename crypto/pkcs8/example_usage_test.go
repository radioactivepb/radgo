package pkcs8_test

import (
	"crypto/x509"
	"encoding/pem"
	"fmt"

	"git.radon.win/radon/radlib-go/v2/crypto/pkcs8"
)

// DecryptPKCS8 works on the DER body of an encrypted key. A wrong password
// is reported as an error.
func ExampleDecryptPKCS8() {
	blk, _ := pem.Decode([]byte(encrypted))

	_, err := pkcs8.DecryptPKCS8(blk.Bytes, []byte("wrong"))
	fmt.Println("wrong password rejected:", err != nil)

	der, err := pkcs8.DecryptPKCS8(blk.Bytes, []byte("s3cret"))
	if err != nil {
		panic(err)
	}
	key, err := x509.ParsePKCS8PrivateKey(der)
	fmt.Printf("%T %v\n", key, err)
	// Output:
	// wrong password rejected: true
	// *ecdsa.PrivateKey <nil>
}
