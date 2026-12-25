package dtls

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// As in crypto/tls, a server that asks for a client certificate calls
// VerifyPeerCertificate when the client sends none, with no certificates.
func TestVerifyPeerCertificateWithoutClientCert(t *testing.T) {
	errNoCert := errors.New("client certificate wanted")
	for _, c := range []struct {
		auth           tls.ClientAuthType
		calls          int
		ok             bool // the handshake completes when the callback accepts
		send, callback bool
	}{
		{auth: tls.NoClientCert, callback: true, ok: true},
		{auth: tls.RequestClientCert, callback: true, calls: 1, ok: true},
		{auth: tls.VerifyClientCertIfGiven, callback: true, calls: 1, ok: true},
		{auth: tls.RequestClientCert, ok: true},
		{auth: tls.RequireAnyClientCert, callback: true},
		{auth: tls.RequireAndVerifyClientCert, callback: true},
		{auth: tls.RequestClientCert, callback: true, send: true, calls: 1, ok: true},
	} {
		for _, refuse := range []bool{false, true} {
			calls := 0
			sc := &Config{Certificates: []tls.Certificate{ecdsaCert(t)}, ClientAuth: c.auth}
			cc := &Config{InsecureSkipVerify: true}
			if c.send {
				cc.Certificates = []tls.Certificate{ecdsaCert(t)}
			}
			if c.callback {
				sc.VerifyPeerCertificate = func(raw [][]byte, chains [][]*x509.Certificate) error {
					calls++
					if c.send != (len(raw) == 1 && bytes.Equal(raw[0], cc.Certificates[0].Certificate[0])) || len(chains) != 0 {
						t.Errorf("%v: %d certificates, %d chains", c.auth, len(raw), len(chains))
					}
					if refuse {
						return errNoCert
					}
					return nil
				}
			}
			a, b := pipe()
			client, server := Client(a, cc), Server(b, sc)
			ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(20*time.Second, 80*time.Second))
			cerr := make(chan error, 1)
			go func() { cerr <- client.HandshakeContext(ctx) }()
			serr := server.HandshakeContext(ctx)
			if err := <-cerr; (err == nil) != (serr == nil) {
				t.Errorf("%v, refuse %v: client %v, server %v", c.auth, refuse, err, serr)
			}
			cancel()
			if calls != c.calls {
				t.Errorf("%v: callback called %d times, want %d", c.auth, calls, c.calls)
			}
			if want := c.ok && !(refuse && c.calls > 0); (serr == nil) != want {
				t.Errorf("%v, refuse %v: server: %v, want success %v", c.auth, refuse, serr, want)
			}
			if refuse && c.calls > 0 && !errors.Is(serr, errNoCert) {
				t.Errorf("%v: server: %v, want the callback's error", c.auth, serr)
			}
			if n := len(server.ConnectionState().PeerCertificates); serr == nil && (n != 0) != c.send {
				t.Errorf("%v: %d peer certificates", c.auth, n)
			}
			client.Close()
			server.Close()
		}
	}
}
