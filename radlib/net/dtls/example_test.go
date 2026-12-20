package dtls_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"math/big"
	"net"
	"time"

	"git.radon.win/radon/radlib-go/v2/net/dtls"
)

// selfSigned makes the kind of throwaway certificate WebRTC endpoints use.
func selfSigned() tls.Certificate {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "WebRTC"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(30 * 24 * time.Hour)}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// A WebRTC-style DTLS client: no CA verification, but the peer certificate
// must match the SHA-256 fingerprint received out of band (in SDP).
func ExampleClient() {
	cert := selfSigned()
	var expected [32]byte // from the remote SDP's a=fingerprint line

	udp, err := net.Dial("udp", "198.51.100.10:5000")
	if err != nil {
		fmt.Println(err)
		return
	}
	conn := dtls.Client(udp, &dtls.Config{
		Certificates:       []tls.Certificate{cert},
		InsecureSkipVerify: true,
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if sha256.Sum256(raw[0]) != expected {
				return errors.New("fingerprint mismatch")
			}
			return nil
		},
		SRTPProtectionProfiles: []dtls.SRTPProtectionProfile{dtls.SRTP_AEAD_AES_128_GCM, dtls.SRTP_AES128_CM_HMAC_SHA1_80},
	})
	defer conn.Close()
	if err := conn.Handshake(); err != nil {
		fmt.Println(err)
		return
	}
	state := conn.ConnectionState()
	keys, _ := state.ExportKeyingMaterial("EXTRACTOR-dtls_srtp", nil, 56)
	fmt.Println(dtls.CipherSuiteName(state.CipherSuite), state.SRTPProtectionProfile, len(keys))
}
