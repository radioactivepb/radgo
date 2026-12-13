package ocsp_test

import (
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"

	"git.radon.win/radon/radlib-go/v2/crypto/ocsp"
)

func cert(file string) *x509.Certificate {
	b, _ := os.ReadFile(file)
	blk, _ := pem.Decode(b)
	c, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		panic(err)
	}
	return c
}

// A response (from an OCSP responder or a stapled TLS response, see
// tls.ConnectionState.OCSPResponse) is checked against the certificate
// and its issuer before its status is trusted.
func Example() {
	issuer, leaf := cert("testdata/ca.pem"), cert("testdata/revoked.pem")
	der, _ := os.ReadFile("testdata/revoked.ocsp")
	resp, err := ocsp.ParseResponseForCert(der, leaf, issuer)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(resp.Status, resp.RevocationReason) // 1 is keyCompromise
	// Output: revoked 1
}
