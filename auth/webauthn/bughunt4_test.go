package webauthn

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/crypto/cose"
	"git.radon.win/radon/radlib-go/v2/encoding/cbor"
)

// TestB4HugeRSAAttestationCert: a packed attestation certificate with an
// RSA key over cose.MaxRSABits is rejected before any RSA work (#302).
func TestB4HugeRSAAttestationCert(t *testing.T) {
	rp := &RelyingParty{ID: "example.com", Origins: []string{"https://example.com"}}
	co, sess, err := rp.BeginRegistration(User{ID: []byte("u"), Name: "a"}, &RegistrationOptions{Attestation: "direct"})
	if err != nil {
		t.Fatal(err)
	}
	key := newSoftKey()
	signer, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	bits := 65536
	n, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), uint(bits)))
	n.SetBit(n, bits-1, 1)
	n.SetBit(n, 0, 1)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "x"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &rsa.PublicKey{N: n, E: 65537}, signer)
	if err != nil {
		t.Fatal(err)
	}
	sig := make([]byte, len(n.Bytes()))
	sig[len(sig)-1] = 2
	ao, _ := cbor.Marshal(map[string]any{"fmt": "packed", "authData": key.authData(co.RP.ID, true),
		"attStmt": map[string]any{"alg": cose.RS256, "sig": sig, "x5c": [][]byte{der}}})
	cd := clientData("webauthn.create", co.Challenge, "https://example.com")
	_, err = rp.VerifyRegistration(sess, cd, ao)
	if err == nil || !strings.Contains(err.Error(), "maximum") {
		t.Errorf("%d-bit attestation key: err %v, want the size limit", bits, err)
	}
}
