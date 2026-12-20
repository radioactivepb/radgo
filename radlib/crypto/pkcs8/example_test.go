package pkcs8_test

import (
	"crypto/x509"
	"encoding/pem"
	"fmt"

	"git.radon.win/radon/radlib-go/v2/crypto/pkcs8"
)

// Made with: openssl pkcs8 -topk8 -v2 aes-256-cbc -v2prf hmacWithSHA256 -passout pass:s3cret
const encrypted = `-----BEGIN ENCRYPTED PRIVATE KEY-----
MIHsMFcGCSqGSIb3DQEFDTBKMCkGCSqGSIb3DQEFDDAcBAhUQ31cViVksgICCAAw
DAYIKoZIhvcNAgkFADAdBglghkgBZQMEASoEEGIw7VRT7CISxadr9LJZQhUEgZDR
4FvAJtxvtRm1i1j3sv23B3mbA2ajQ2l8xDMiCe2zOVyDacgUXbRkoP6EV1UlGJ1V
JJwulJ+GkjNmCToAD0o7rNpoVTh7WGoke4eUOti4j4qbkhpmZ88s8S6A7kQ0iJnQ
xIUlwkPQkYuomyhZENwocHwJrpeeTsGGE8npB1Qj7vXVqP1EL6ho5hNH1we9Hdw=
-----END ENCRYPTED PRIVATE KEY-----`

// DecryptPEM turns an encrypted key block (PKCS #8 or legacy OpenSSL PEM)
// into a plain one that crypto/x509 can parse.
func Example() {
	blk, _ := pem.Decode([]byte(encrypted))
	fmt.Println(pkcs8.IsEncrypted(blk))

	plain, err := pkcs8.DecryptPEM(blk, []byte("s3cret"))
	if err != nil {
		panic(err)
	}
	key, err := x509.ParsePKCS8PrivateKey(plain.Bytes)
	fmt.Printf("%s %T %v\n", plain.Type, key, err)
	// Output:
	// true
	// PRIVATE KEY *ecdsa.PrivateKey <nil>
}
