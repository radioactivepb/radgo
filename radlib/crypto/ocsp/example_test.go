package ocsp_test

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"time"

	"git.radon.win/radon/radgo/radlib/crypto/ocsp"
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

// A saved response is refused once a newer one was due. With a live
// response, pass time.Now().
func ExampleResponse_CheckFresh() {
	issuer, leaf := cert("testdata/ca.pem"), cert("testdata/revoked.pem")
	der, _ := os.ReadFile("testdata/revoked.ocsp")
	resp, err := ocsp.ParseResponseForCert(der, leaf, issuer)
	if err != nil {
		fmt.Println(err)
		return
	}
	skew := 5 * time.Minute
	fmt.Println(resp.CheckFresh(resp.ThisUpdate.Add(time.Hour), skew))
	err = resp.CheckFresh(resp.NextUpdate.Add(time.Hour), skew)
	fmt.Println(errors.Is(err, ocsp.ErrStale))
	// Output:
	// <nil>
	// true
}
