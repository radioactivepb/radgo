package ocsp

import (
	"bytes"
	"crypto/x509"
	"encoding/asn1"
	"encoding/pem"
	"os"
	"testing"
	"time"
)

func load(t *testing.T, name string) *x509.Certificate {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	blk, _ := pem.Decode(b)
	c, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// testdata was made with "openssl ocsp -index ... -respout", signed both by
// the CA and by a delegated responder.
func TestOpenSSLResponses(t *testing.T) {
	ca, good, revoked := load(t, "ca.pem"), load(t, "good.pem"), load(t, "revoked.pem")
	// The delegated responder certificate in testdata is short-lived.
	defer func() { timeNow = time.Now }()
	timeNow = func() time.Time { return time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC) }
	for _, c := range []struct {
		file   string
		cert   *x509.Certificate
		status Status
	}{
		{"good.ocsp", good, Good},
		{"good.deleg.ocsp", good, Good},
		{"revoked.ocsp", revoked, Revoked},
		{"revoked.deleg.ocsp", revoked, Revoked},
	} {
		der, err := os.ReadFile("testdata/" + c.file)
		if err != nil {
			t.Fatal(err)
		}
		r, err := ParseResponseForCert(der, c.cert, ca)
		if err != nil {
			t.Errorf("%s: %v", c.file, err)
			continue
		}
		if r.Status != c.status {
			t.Errorf("%s: status %v want %v", c.file, r.Status, c.status)
		}
		if c.status == Revoked && r.RevocationReason != 1 {
			t.Errorf("%s: reason %d want 1", c.file, r.RevocationReason)
		}
		// asking about the other certificate finds no entry
		other := good
		if c.cert == good {
			other = revoked
		}
		if _, err := ParseResponseForCert(der, other, ca); err == nil {
			t.Errorf("%s: matched the wrong certificate", c.file)
		}
		// an expired delegated responder certificate is refused
		if c.file == "good.deleg.ocsp" || c.file == "revoked.deleg.ocsp" {
			timeNow = func() time.Time { return time.Date(2027, 6, 1, 0, 0, 0, 0, time.UTC) }
			if _, err := ParseResponseForCert(der, c.cert, ca); err == nil {
				t.Errorf("%s: expired responder certificate accepted", c.file)
			}
			timeNow = func() time.Time { return time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC) }
		}
		// a responder that is not the issuer of the certificate is refused
		if _, err := ParseResponseForCert(der, c.cert, good); err == nil {
			t.Errorf("%s: accepted with the wrong issuer", c.file)
		}
		// Any change to the signed data or the signature must be noticed.
		// (The certificates after the signature are not signed; a broken
		// one only matters when it is the signer.)
		var outer responseASN1
		var basic basicResponse
		if _, err := asn1.Unmarshal(der, &outer); err != nil {
			t.Fatal(err)
		}
		if _, err := asn1.Unmarshal(outer.Response.Response, &basic); err != nil {
			t.Fatal(err)
		}
		for _, part := range [][]byte{basic.TBS.FullBytes, basic.Signature.Bytes} {
			at := bytes.Index(der, part)
			if at < 0 {
				t.Fatalf("%s: cannot locate signed data", c.file)
			}
			for i := at; i < at+len(part); i++ {
				bad := append([]byte(nil), der...)
				bad[i] ^= 1
				if _, err := ParseResponseForCert(bad, c.cert, ca); err == nil {
					t.Fatalf("%s: response corrupted at byte %d accepted", c.file, i)
				}
			}
		}
	}
}
