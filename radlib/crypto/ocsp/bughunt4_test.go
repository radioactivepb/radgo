package ocsp

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"math/big"
	"strings"
	"testing"
	"time"
)

// TestB4HugeRSAResponderCerts: ParseResponseForCert checks that the issuer
// signed each embedded certificate before verifying the response with that
// certificate's (attacker-chosen, possibly huge) key (#303).
func TestB4HugeRSAResponderCerts(t *testing.T) {
	ca := mkCert(t, "ca", nil, true, nil, time.Now().Add(time.Hour))
	leaf := mkCert(t, "leaf", ca, false, nil, time.Now().Add(time.Hour))
	good := mkResp(t, leaf.c, ca.c, ca) // a valid response, for its TBS
	var r responseASN1
	if _, err := asn1.Unmarshal(good, &r); err != nil {
		t.Fatal(err)
	}
	var b basicResponse
	if _, err := asn1.Unmarshal(r.Response.Response, &b); err != nil {
		t.Fatal(err)
	}
	const bits = 131072
	junk, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	var certs []asn1.RawValue
	for i := 0; i < 8; i++ {
		n, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), bits))
		n.SetBit(n, bits-1, 1)
		n.SetBit(n, 0, 1)
		tmpl := &x509.Certificate{SerialNumber: big.NewInt(int64(i + 1)), Subject: pkix.Name{CommonName: "r"},
			NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &rsa.PublicKey{N: n, E: 65537}, junk)
		if err != nil {
			t.Fatal(err)
		}
		certs = append(certs, asn1.RawValue{FullBytes: der})
	}
	sig := make([]byte, bits/8)
	sig[len(sig)-1] = 2
	basic, err := asn1.Marshal(struct {
		TBS       asn1.RawValue
		SigAlg    pkix.AlgorithmIdentifier
		Signature asn1.BitString
		Certs     []asn1.RawValue `asn1:"explicit,tag:0"`
	}{asn1.RawValue{FullBytes: b.TBS.FullBytes}, pkix.AlgorithmIdentifier{Algorithm: asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 11}},
		asn1.BitString{Bytes: sig, BitLength: 8 * len(sig)}, certs})
	if err != nil {
		t.Fatal(err)
	}
	der, err := asn1.Marshal(responseASN1{Status: 0, Response: responseBytes{oidBasic, basic}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = ParseResponseForCert(der, leaf.c, ca.c)
	if err == nil || !strings.Contains(err.Error(), "not signed by the issuer") {
		t.Errorf("err %v, want the issuer check to reject the certificates", err)
	}
}
