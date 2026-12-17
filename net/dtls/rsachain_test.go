package dtls

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"testing"
	"time"
)

// #361 review: an intermediate certificate with an oversized RSA key is
// refused before chain verification would check signatures made with it.
func TestCheckRSASizesIntermediate(t *testing.T) {
	signer, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	n := new(big.Int).Lsh(big.NewInt(1), maxRSABits+8)
	n.Add(n, big.NewInt(1))
	huge := &rsa.PublicKey{N: n, E: 65537}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "huge intermediate"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, huge, signer)
	if err != nil {
		t.Fatal(err)
	}
	x, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	leafKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl.Subject.CommonName = "leaf"
	tmpl.IsCA = false
	lder, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &leafKey.PublicKey, signer)
	if err != nil {
		t.Fatal(err)
	}
	leaf, _ := x509.ParseCertificate(lder)
	if err := checkRSASizes([]*x509.Certificate{leaf, x}); err == nil {
		t.Fatal("chain with a huge RSA intermediate accepted")
	}
	if err := checkRSASizes([]*x509.Certificate{leaf}); err != nil {
		t.Fatalf("ECDSA leaf refused: %v", err)
	}
}
