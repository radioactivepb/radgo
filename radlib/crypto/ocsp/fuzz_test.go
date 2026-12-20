package ocsp

import (
	"crypto/x509"
	"testing"
)

func FuzzParseResponse(f *testing.F) {
	f.Add([]byte{0x30, 0x03, 0x0a, 0x01, 0x00})
	f.Add([]byte{0x30, 0x03, 0x0a, 0x01, 0x06})
	f.Fuzz(func(t *testing.T, b []byte) {
		ParseResponseForCert(b, &x509.Certificate{}, &x509.Certificate{})
	})
}
