package ocsp

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"math/big"
	"strings"
	"testing"
	"time"
)

type tcert struct {
	c *x509.Certificate
	k *ecdsa.PrivateKey
}

func mkCert(t *testing.T, cn string, parent *tcert, ca bool, eku []x509.ExtKeyUsage, notAfter time.Time) *tcert {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, _ := rand.Int(rand.Reader, big.NewInt(1<<62))
	tmpl := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: cn},
		NotBefore: time.Now().Add(-48 * time.Hour), NotAfter: notAfter,
		IsCA: ca, BasicConstraintsValid: true, ExtKeyUsage: eku,
		KeyUsage: x509.KeyUsageDigitalSignature,
	}
	if ca {
		tmpl.KeyUsage |= x509.KeyUsageCertSign
	}
	pc, pk := tmpl, k
	if parent != nil {
		pc, pk = parent.c, parent.k
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, pc, &k.PublicKey, pk)
	if err != nil {
		t.Fatal(err)
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return &tcert{c, k}
}

// mkResp builds a "good" response for cert (issued by issuer), signed by
// signer and carrying certs.
func mkResp(t *testing.T, cert, issuer *x509.Certificate, signer *tcert, certs ...*x509.Certificate) []byte {
	t.Helper()
	var spki struct {
		Alg pkix.AlgorithmIdentifier
		Key asn1.BitString
	}
	if _, err := asn1.Unmarshal(issuer.RawSubjectPublicKeyInfo, &spki); err != nil {
		t.Fatal(err)
	}
	nh, kh := sha1.Sum(issuer.RawSubject), sha1.Sum(spki.Key.RightAlign())
	type single struct {
		CertID     certID
		Good       asn1.RawValue
		ThisUpdate time.Time `asn1:"generalized"`
		NextUpdate time.Time `asn1:"generalized,explicit,tag:0"`
	}
	skh := sha1.Sum(signer.c.RawSubjectPublicKeyInfo)
	tbs, err := asn1.Marshal(struct {
		ByKey      []byte    `asn1:"explicit,tag:2"`
		ProducedAt time.Time `asn1:"generalized"`
		Responses  []single
	}{skh[:], time.Now().UTC(), []single{{
		CertID:     certID{HashAlg: pkix.AlgorithmIdentifier{Algorithm: asn1.ObjectIdentifier{1, 3, 14, 3, 2, 26}}, NameHash: nh[:], IssuerKeyHash: kh[:], Serial: cert.SerialNumber},
		Good:       asn1.RawValue{Class: asn1.ClassContextSpecific, Tag: 0},
		ThisUpdate: time.Now().Add(-time.Hour).UTC(), NextUpdate: time.Now().Add(time.Hour).UTC(),
	}}})
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256(tbs)
	sig, err := signer.k.Sign(rand.Reader, h[:], crypto.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	type basicNoCerts struct {
		TBS       asn1.RawValue
		SigAlg    pkix.AlgorithmIdentifier
		Signature asn1.BitString
	}
	core := basicNoCerts{asn1.RawValue{FullBytes: tbs}, pkix.AlgorithmIdentifier{Algorithm: asn1.ObjectIdentifier{1, 2, 840, 10045, 4, 3, 2}}, asn1.BitString{Bytes: sig, BitLength: 8 * len(sig)}}
	var basic []byte
	if len(certs) == 0 {
		basic, err = asn1.Marshal(core)
	} else {
		var raws []asn1.RawValue
		for _, c := range certs {
			raws = append(raws, asn1.RawValue{FullBytes: c.Raw})
		}
		basic, err = asn1.Marshal(struct {
			TBS       asn1.RawValue
			SigAlg    pkix.AlgorithmIdentifier
			Signature asn1.BitString
			Certs     []asn1.RawValue `asn1:"explicit,tag:0"`
		}{core.TBS, core.SigAlg, core.Signature, raws})
	}
	if err != nil {
		t.Fatal(err)
	}
	out, err := asn1.Marshal(responseASN1{Status: 0, Response: responseBytes{oidBasic, basic}})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Who may sign a response (RFC 6960 4.2.2.2).
func TestResponderAuthorization(t *testing.T) {
	far := time.Now().Add(24 * time.Hour)
	ocspEKU := []x509.ExtKeyUsage{x509.ExtKeyUsageOCSPSigning}
	ca := mkCert(t, "CA", nil, true, nil, far)
	leaf := mkCert(t, "leaf", ca, false, nil, far)
	otherCA := mkCert(t, "CA", nil, true, nil, far) // same name, different key
	deleg := mkCert(t, "responder", ca, false, ocspEKU, far)
	noEKU := mkCert(t, "responder", ca, false, []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, far)
	anyEKU := mkCert(t, "responder", ca, false, []x509.ExtKeyUsage{x509.ExtKeyUsageAny}, far)
	foreign := mkCert(t, "responder", otherCA, false, ocspEKU, far)
	selfSigned := mkCert(t, "responder", nil, false, ocspEKU, far)
	expired := mkCert(t, "responder", ca, false, ocspEKU, time.Now().Add(-time.Hour))
	subCA := mkCert(t, "sub", ca, true, ocspEKU, far)
	grandchild := mkCert(t, "responder", subCA, false, ocspEKU, far)

	for _, c := range []struct {
		name   string
		signer *tcert
		certs  []*x509.Certificate
		want   string // "" = accepted, else substring of the error
	}{
		{"issuer", ca, nil, ""},
		{"issuer, own certificate included", ca, []*x509.Certificate{ca.c}, ""},
		{"issuer, unrelated certificate included", ca, []*x509.Certificate{foreign.c}, ""},
		{"delegate", deleg, []*x509.Certificate{deleg.c}, ""},
		{"delegate listed second", deleg, []*x509.Certificate{ca.c, deleg.c}, ""},
		{"delegate after an unauthorized certificate", deleg, []*x509.Certificate{noEKU.c, deleg.c}, ""},
		{"delegate certificate missing", deleg, nil, "bad signature"},
		{"delegate without OCSPSigning", noEKU, []*x509.Certificate{noEKU.c}, "not authorized"},
		{"delegate with anyExtendedKeyUsage", anyEKU, []*x509.Certificate{anyEKU.c}, "not authorized"},
		{"delegate of another CA with the same name", foreign, []*x509.Certificate{foreign.c}, "not signed by the issuer"},
		{"self-signed responder", selfSigned, []*x509.Certificate{selfSigned.c}, "not signed by the issuer"},
		{"expired delegate", expired, []*x509.Certificate{expired.c}, "expired"},
		{"delegate of a subordinate CA", grandchild, []*x509.Certificate{grandchild.c, subCA.c}, "not signed by the issuer"},
		{"other CA itself", otherCA, []*x509.Certificate{otherCA.c}, "not signed by the issuer"},
		{"the leaf itself", leaf, []*x509.Certificate{leaf.c}, "not authorized"},
	} {
		der := mkResp(t, leaf.c, ca.c, c.signer, c.certs...)
		r, err := ParseResponseForCert(der, leaf.c, ca.c)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.want == "" && r.Status != Good:
			t.Errorf("%s: status %v", c.name, r.Status)
		case c.want != "" && err == nil:
			t.Errorf("%s: accepted", c.name)
		case c.want != "" && !strings.Contains(err.Error(), c.want):
			t.Errorf("%s: error %q, want %q", c.name, err, c.want)
		}
	}
	// A response about the issuer's namesake must not match (CertID key hash).
	leaf2 := mkCert(t, "leaf", otherCA, false, nil, far)
	leaf2.c.SerialNumber = leaf.c.SerialNumber
	if _, err := ParseResponseForCert(mkResp(t, leaf.c, otherCA.c, ca), leaf2.c, ca.c); err == nil {
		t.Error("CertID with another issuer key matched")
	}
	if _, err := ParseResponseForCert(mkResp(t, leaf.c, ca.c, ca), leaf.c, nil); err == nil {
		t.Error("nil issuer accepted")
	}
}
