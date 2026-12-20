package ocsp_test

import (
	"fmt"
	"os"

	"git.radon.win/radon/radlib-go/v2/crypto/ocsp"
)

// A response is only accepted for the certificate it was issued about.
// Passing the wrong certificate is an error, not a status.
func ExampleParseResponseForCert() {
	issuer := cert("testdata/ca.pem")
	der, err := os.ReadFile("testdata/revoked.ocsp")
	if err != nil {
		panic(err)
	}
	_, err = ocsp.ParseResponseForCert(der, issuer, issuer)
	fmt.Println(err != nil)
	// Output: true
}
