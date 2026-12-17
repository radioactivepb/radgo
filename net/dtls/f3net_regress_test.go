package dtls

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"testing"
	"time"
)

// Regression test for #361; the text below describes the bug it caught.
// verify() is called with the public key of the peer's certificate as
// parsed (handshake_server.go: CertificateVerify, for any client that
// presents a certificate; handshake_client.go: ServerKeyExchange). Nothing
// limits the RSA modulus: a handshake message may be 128 KiB and a signature
// 65535 bytes, so the peer can use a modulus of up to 524280 bits.
// crypto/tls refuses RSA certificate keys over 8192 bits for this reason.
// 262144 bits is used here to keep the test short.
func TestHugeRSAPeerKeyRefused(t *testing.T) {
	const bits = 262144
	nb := make([]byte, bits/8)
	rand.Read(nb)
	nb[0] |= 0x80
	nb[len(nb)-1] |= 1
	// The key arrives in a certificate, as verifyChain parses it (auth.go).
	ca, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "peer"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &rsa.PublicKey{N: new(big.Int).SetBytes(nb), E: 65537}, ca)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Skipf("certificate refused: %v", err)
	}
	pub := leaf.PublicKey
	sig := make([]byte, bits/8) // same length as the modulus, value 1
	sig[len(sig)-1] = 1
	if len(sig) > 65535 || len(der)+6 > maxHandshakeMessage {
		t.Fatal("test key does not fit the handshake limits")
	}
	start := time.Now()
	err = verify(pub, sigRSAPKCS1SHA256, []byte("transcript"), sig)
	if d := time.Since(start); d > time.Second {
		t.Fatalf("verify with a %d-bit RSA peer key took %v (err: %v)", bits, d, err)
	}
	if a, ok := err.(*Alert); !ok || a.Description != alertBadCertificate {
		t.Errorf("verify with a %d-bit RSA key: %v, want a bad_certificate alert", bits, err)
	}
}

// Regression test for #365; the text below describes the bug it caught.
// Once the server has the client's ClientKeyExchange it installs the epoch 1
// keys (establishKeys) and then waits for the client's Finished, for up to
// eight retransmission timeouts (minutes). Every application data record
// that arrives in that window is appended to c.appData (conn.go
// processRecord) with no limit; nothing reads the queue before the
// handshake ends. A client that never sends Finished needs no certificate
// (unless the server asks for one) to make the server hold everything it
// sends.
//
// The test takes a finished handshake and puts the server back in the
// state it is in between ClientKeyExchange and Finished (keys installed,
// hsDone false), then feeds it the client's records.
func TestAppDataBoundedBeforeFinished(t *testing.T) {
	a, b := pipe()
	cert := ecdsaCert(t)
	cl, sv := handshakePair(t, &Config{InsecureSkipVerify: true}, &Config{Certificates: []tls.Certificate{cert}}, a, b)
	defer cl.Close()
	defer sv.Close()
	sv.hsDone = false // waiting for Finished again
	msg := make([]byte, 1100)
	dgram := make([]byte, 2048)
	const n = 2000
	for i := 0; i < n; i++ {
		if _, err := cl.Write(msg); err != nil {
			t.Fatal(err)
		}
		k, err := b.Read(dgram) // straight off the wire, as nextMessage's readDatagram does
		if err != nil {
			t.Fatal(err)
		}
		if err := sv.processRecords(dgram[:k]); err != nil {
			t.Fatal(err)
		}
	}
	held := 0
	for _, d := range sv.appData {
		held += len(d)
	}
	if held > 1<<20 {
		t.Fatalf("server holds %d application data records (%d MiB) while the handshake is unfinished", len(sv.appData), held>>20)
	}
}
