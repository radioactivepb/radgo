package dtls

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"math/big"
	mrand "math/rand"
	"net"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/internal/deadline"
	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// pipeConn is one end of an in-memory datagram pipe with optional loss.
type pipeConn struct {
	in   chan []byte
	out  chan []byte
	drop func([]byte) bool
	done chan struct{}
	once sync.Once
	rd   deadline.Timer
	peer *pipeConn
	mu   sync.Mutex
	sent int
}

func pipe() (*pipeConn, *pipeConn) {
	a2b, b2a := make(chan []byte, 256), make(chan []byte, 256)
	a := &pipeConn{in: b2a, out: a2b, done: make(chan struct{})}
	b := &pipeConn{in: a2b, out: b2a, done: make(chan struct{})}
	a.peer, b.peer = b, a
	return a, b
}

func (p *pipeConn) Read(b []byte) (int, error) {
	select {
	case d := <-p.in:
		return copy(b, d), nil
	case <-p.done:
		return 0, net.ErrClosed
	case <-p.rd.Done():
		return 0, deadline.Error{}
	}
}

func (p *pipeConn) Write(b []byte) (int, error) {
	p.mu.Lock()
	p.sent++
	drop := p.drop != nil && p.drop(b)
	p.mu.Unlock()
	if drop {
		return len(b), nil
	}
	select {
	case p.out <- append([]byte(nil), b...):
	case <-p.done:
		return 0, net.ErrClosed
	default:
	}
	return len(b), nil
}

func (p *pipeConn) Close() error                       { p.once.Do(func() { close(p.done) }); return nil }
func (p *pipeConn) LocalAddr() net.Addr                { return &net.UDPAddr{} }
func (p *pipeConn) RemoteAddr() net.Addr               { return &net.UDPAddr{} }
func (p *pipeConn) SetDeadline(t time.Time) error      { p.rd.Set(t); return nil }
func (p *pipeConn) SetReadDeadline(t time.Time) error  { p.rd.Set(t); return nil }
func (p *pipeConn) SetWriteDeadline(t time.Time) error { return nil }

func selfSigned(t testing.TB, key crypto.Signer) tls.Certificate {
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "WebRTC"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		DNSNames:              []string{"dtls.test"},
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func ecdsaCert(t testing.TB) tls.Certificate {
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	return selfSigned(t, k)
}

var rsaKey *rsa.PrivateKey

func rsaCert(t testing.TB) tls.Certificate {
	if rsaKey == nil {
		rsaKey, _ = rsa.GenerateKey(rand.Reader, 2048)
	}
	return selfSigned(t, rsaKey)
}

func ed25519Cert(t testing.TB) tls.Certificate {
	_, k, _ := ed25519.GenerateKey(rand.Reader)
	return selfSigned(t, k)
}

func handshakePair(t *testing.T, cc, sc *Config, a, b net.Conn) (*Conn, *Conn) {
	t.Helper()
	client, server := Client(a, cc), Server(b, sc)
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(20*time.Second, 80*time.Second))
	defer cancel()
	errc := make(chan error, 1)
	go func() { errc <- server.HandshakeContext(ctx) }()
	if err := client.HandshakeContext(ctx); err != nil {
		t.Fatalf("client: %v", err)
	}
	if err := <-errc; err != nil {
		t.Fatalf("server: %v", err)
	}
	return client, server
}

func echo(y *Conn) {
	buf := make([]byte, 20000)
	for {
		k, err := y.Read(buf)
		if err != nil {
			return
		}
		y.Write(buf[:k])
	}
}

func exchange(t *testing.T, x, y *Conn, n int) {
	t.Helper()
	if y != nil {
		go echo(y)
	}
	exchangeOnly(t, x, n)
}

func exchangeOnly(t *testing.T, x *Conn, n int) {
	buf := make([]byte, 20000)
	for i := 0; i < n; i++ {
		msg := bytes.Repeat([]byte{byte(i)}, 1+i*97%1100)
		if _, err := x.Write(msg); err != nil {
			t.Fatal(err)
		}
		x.SetReadDeadline(time.Now().Add(5 * time.Second))
		k, err := x.Read(buf)
		if err != nil {
			t.Fatalf("read %d: %v", i, err)
		}
		if !bytes.Equal(buf[:k], msg) {
			t.Fatalf("echo %d mismatch", i)
		}
	}
}

func TestHandshakeMatrix(t *testing.T) {
	certs := map[string]func(testing.TB) tls.Certificate{"ecdsa": ecdsaCert, "rsa": rsaCert, "ed25519": ed25519Cert}
	for name, mk := range certs {
		for _, suite := range cipherSuites {
			if suite.ecdsa != (name != "rsa") {
				continue
			}
			for _, hvr := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/hvr=%v", name, suite.name, hvr), func(t *testing.T) {
					sc := &Config{Certificates: []tls.Certificate{mk(t)}, ClientAuth: tls.RequireAnyClientCert,
						InsecureSkipHelloVerify: !hvr, CipherSuites: []uint16{suite.id},
						SRTPProtectionProfiles: []SRTPProtectionProfile{SRTP_AEAD_AES_128_GCM, SRTP_AES128_CM_HMAC_SHA1_80}}
					var gotClientCert []byte
					sc.VerifyPeerCertificate = func(raw [][]byte, _ [][]*x509.Certificate) error {
						gotClientCert = raw[0]
						return nil
					}
					clientCert := ecdsaCert(t)
					cc := &Config{Certificates: []tls.Certificate{clientCert}, InsecureSkipVerify: true,
						SRTPProtectionProfiles: []SRTPProtectionProfile{SRTP_AES128_CM_HMAC_SHA1_80, SRTP_AEAD_AES_128_GCM}}
					a, b := pipe()
					x, y := handshakePair(t, cc, sc, a, b)
					cs, ss := x.ConnectionState(), y.ConnectionState()
					if cs.CipherSuite != suite.id || ss.CipherSuite != suite.id {
						t.Fatalf("suite %x %x", cs.CipherSuite, ss.CipherSuite)
					}
					if cs.SRTPProtectionProfile != SRTP_AEAD_AES_128_GCM || ss.SRTPProtectionProfile != SRTP_AEAD_AES_128_GCM {
						t.Fatalf("srtp %v %v", cs.SRTPProtectionProfile, ss.SRTPProtectionProfile)
					}
					if !cs.ExtendedMasterSecret {
						t.Fatal("no EMS")
					}
					if !bytes.Equal(gotClientCert, clientCert.Certificate[0]) {
						t.Fatal("client certificate not seen")
					}
					k1, _ := cs.ExportKeyingMaterial("EXTRACTOR-dtls_srtp", nil, 60)
					k2, _ := ss.ExportKeyingMaterial("EXTRACTOR-dtls_srtp", nil, 60)
					if !bytes.Equal(k1, k2) || len(k1) != 60 {
						t.Fatal("exporter mismatch")
					}
					exchange(t, x, y, 20)
				})
			}
		}
	}
}

func TestLossyHandshake(t *testing.T) {
	for seed := int64(0); seed < 8; seed++ {
		r := mrand.New(mrand.NewSource(seed))
		var mu sync.Mutex
		drop := func([]byte) bool {
			mu.Lock()
			defer mu.Unlock()
			return r.Intn(3) == 0
		}
		a, b := pipe()
		a.drop, b.drop = drop, drop
		cfg := func() *Config {
			return &Config{Certificates: []tls.Certificate{ecdsaCert(t)}, InsecureSkipVerify: true,
				RetransmitInterval: 20 * time.Millisecond, ClientAuth: tls.RequireAnyClientCert, MTU: 300}
		}
		// The server must keep reading after its handshake so that it can
		// retransmit its final flight if that is lost.
		client, server := Client(a, cfg()), Server(b, cfg())
		go func() {
			if server.Handshake() == nil {
				echo(server)
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(20*time.Second, 80*time.Second))
		if err := client.HandshakeContext(ctx); err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		cancel()
		for _, p := range []*pipeConn{a, b} {
			p.mu.Lock()
			p.drop = nil
			p.mu.Unlock()
		}
		exchangeOnly(t, client, 3)
	}
}

func TestFragmentation(t *testing.T) {
	// A large RSA chain with a 200-byte MTU forces many fragments.
	a, b := pipe()
	sc := &Config{Certificates: []tls.Certificate{rsaCert(t)}, MTU: 200, InsecureSkipHelloVerify: false}
	cc := &Config{InsecureSkipVerify: true, MTU: 200}
	x, y := handshakePair(t, cc, sc, a, b)
	exchange(t, x, y, 5)
}

func TestVerification(t *testing.T) {
	ca := ecdsaCert(t)
	pool := x509.NewCertPool()
	leaf, _ := x509.ParseCertificate(ca.Certificate[0])
	pool.AddCert(leaf)
	// Good name.
	a, b := pipe()
	handshakePair(t, &Config{RootCAs: pool, ServerName: "dtls.test"}, &Config{Certificates: []tls.Certificate{ca}}, a, b)
	// Bad name.
	a, b = pipe()
	client := Client(a, &Config{RootCAs: pool, ServerName: "other.test"})
	server := Server(b, &Config{Certificates: []tls.Certificate{ca}})
	go server.Handshake()
	err := client.Handshake()
	var al *Alert
	if !errors.As(err, &al) || al.Description != alertBadCertificate {
		t.Fatalf("bad name accepted: %v", err)
	}
	// Server requires a client certificate the client does not have.
	a, b = pipe()
	client = Client(a, &Config{InsecureSkipVerify: true})
	server = Server(b, &Config{Certificates: []tls.Certificate{ca}, ClientAuth: tls.RequireAnyClientCert})
	errc := make(chan error, 1)
	go func() { errc <- server.Handshake() }()
	client.Handshake()
	if err := <-errc; err == nil {
		t.Fatal("server accepted missing client certificate")
	}
}

func TestNoEMSRefused(t *testing.T) {
	// A client that does not offer EMS (simulated by a server-side check of
	// a hand-built hello) is refused unless AllowLegacyMasterSecret.
	a, b := pipe()
	server := Server(b, &Config{Certificates: []tls.Certificate{ecdsaCert(t)}, InsecureSkipHelloVerify: true})
	errc := make(chan error, 1)
	go func() { errc <- server.Handshake() }()
	c := Client(a, &Config{InsecureSkipVerify: true})
	c.clientRand = make([]byte, 32)
	ch := c.clientHello(nil)
	var exts []extension
	for _, e := range ch.exts {
		if e.typ != extExtendedMasterSecret {
			exts = append(exts, e)
		}
	}
	ch.exts = exts
	c.rto = time.Second
	c.flight = []outgoing{{msg: &handshakeMessage{typ: hsClientHello, body: ch.marshal()}}}
	c.transmitFlight()
	if err := <-errc; err == nil {
		t.Fatal("server accepted a client without extended master secret")
	}
}

func TestCloseNotify(t *testing.T) {
	a, b := pipe()
	cfg := &Config{Certificates: []tls.Certificate{ecdsaCert(t)}, InsecureSkipVerify: true}
	x, y := handshakePair(t, cfg, cfg, a, b)
	x.Close()
	y.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := y.Read(make([]byte, 10)); err == nil || err.Error() != "EOF" {
		t.Fatalf("err %v", err)
	}
}

func TestReplay(t *testing.T) {
	a, b := pipe()
	cfg := &Config{Certificates: []tls.Certificate{ecdsaCert(t)}, InsecureSkipVerify: true}
	x, y := handshakePair(t, cfg, cfg, a, b)
	// Capture a record by wrapping the write side.
	var rec []byte
	a.mu.Lock()
	a.drop = func(p []byte) bool {
		if rec == nil {
			rec = append([]byte(nil), p...)
		}
		return false
	}
	a.mu.Unlock()
	x.Write([]byte("once"))
	buf := make([]byte, 100)
	y.SetReadDeadline(time.Now().Add(time.Second))
	if n, err := y.Read(buf); err != nil || string(buf[:n]) != "once" {
		t.Fatal(err)
	}
	b.in <- rec // replay
	y.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	if _, err := y.Read(buf); err == nil {
		t.Fatal("replayed record accepted")
	}
	// Tampered record.
	x.Write([]byte("twice"))
	y.SetReadDeadline(time.Now().Add(time.Second))
	y.Read(buf)
	bad := append([]byte(nil), rec...)
	bad[len(bad)-1] ^= 1
	bad[10]++ // new sequence number
	b.in <- bad
	y.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	if _, err := y.Read(buf); err == nil {
		t.Fatal("tampered record accepted")
	}
}

func TestReplayWindow(t *testing.T) {
	var w replayWindow
	for _, s := range []uint64{5, 3, 70, 7} {
		if !w.check(s) {
			t.Fatalf("%d rejected", s)
		}
		w.accept(s)
	}
	for _, s := range []uint64{5, 3, 70, 6} {
		if w.check(s) {
			t.Fatalf("%d accepted twice/too old", s)
		}
	}
	if !w.check(69) || !w.check(71) {
		t.Fatal("valid seq rejected")
	}
}

// RFC 5246 PRF test vector (from the IETF TLS WG, P_SHA256).
func TestPRF(t *testing.T) {
	secret := []byte{0x9b, 0xbe, 0x43, 0x6b, 0xa9, 0x40, 0xf0, 0x17, 0xb1, 0x76, 0x52, 0x84, 0x9a, 0x71, 0xdb, 0x35}
	seed := []byte{0xa0, 0xba, 0x9f, 0x93, 0x6c, 0xda, 0x31, 0x18, 0x27, 0xa6, 0xf7, 0x96, 0xff, 0xd5, 0x19, 0x8c}
	out := prf(sha256New, secret, "test label", seed, 16)
	want := []byte{0xe3, 0xf2, 0x29, 0xba, 0x72, 0x7b, 0xe1, 0x7b, 0x8d, 0x12, 0x26, 0x20, 0x55, 0x7c, 0xd4, 0x53}
	if !bytes.Equal(out, want) {
		t.Fatalf("%x", out)
	}
}

func FuzzServerHandshake(f *testing.F) {
	f.Add([]byte{22, 0xfe, 0xfd, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0})
	cert := ecdsaCert(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		a, b := pipe()
		s := Server(b, &Config{Certificates: []tls.Certificate{cert}, InsecureSkipHelloVerify: true})
		b.in <- data
		a.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		s.HandshakeContext(ctx)
	})
}

func FuzzParseMessages(f *testing.F) {
	f.Add([]byte{0xfe, 0xfd, 1, 2})
	f.Fuzz(func(t *testing.T, b []byte) {
		parseClientHello(b)
		parseServerHello(b)
		parseCertificate(b)
		parseServerKeyExchange(b)
		parseCertificateRequest(b)
		parseUseSRTP(b)
		parseALPN(b)
		parseHelloVerifyRequest(b)
	})
}

// plainRecord builds an unprotected epoch 0 record.
func plainRecord(typ byte, seq uint64, payload []byte) []byte {
	return append(appendRecordHeader(nil, typ, versionDTLS12, 0, seq, len(payload)), payload...)
}

// An off-path attacker can inject epoch 0 records. After the handshake
// none of them may end the connection or make us send anything.
func TestSpoofedPlaintextAfterHandshake(t *testing.T) {
	a, b := pipe()
	cfg := &Config{Certificates: []tls.Certificate{ecdsaCert(t)}, InsecureSkipVerify: true}
	x, y := handshakePair(t, cfg, cfg, a, b)
	buf := make([]byte, 100)

	b.in <- plainRecord(typeAlert, 100, []byte{1, alertCloseNotify})
	b.in <- plainRecord(typeAlert, 101, []byte{2, alertHandshakeFailure})
	y.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	var ne net.Error
	if _, err := y.Read(buf); !errors.As(err, &ne) || !ne.Timeout() {
		t.Fatalf("spoofed alert ended the connection: %v", err)
	}

	// A spoofed ClientHello (renegotiation attempt) and a spoofed repeat of
	// an old handshake message must be ignored without a reply.
	ch := (&clientHello{version: versionDTLS12, random: make([]byte, 32), cipherSuites: cfg.suites()}).marshal()
	for i, seq := range []uint16{50, 0} {
		frag := []byte{hsClientHello}
		frag = appendU24(frag, len(ch))
		frag = append(frag, byte(seq>>8), byte(seq))
		frag = appendU24(frag, 0)
		frag = appendU24(frag, len(ch))
		frag = append(frag, ch...)
		b.mu.Lock()
		before := b.sent
		b.mu.Unlock()
		time.Sleep(110 * time.Millisecond) // past the resend rate limit
		b.in <- plainRecord(typeHandshake, 200+uint64(i), frag)
		y.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		if _, err := y.Read(buf); !errors.As(err, &ne) || !ne.Timeout() {
			t.Fatalf("seq %d: %v", seq, err)
		}
		b.mu.Lock()
		after := b.sent
		b.mu.Unlock()
		if after != before {
			t.Fatalf("seq %d: a spoofed handshake record made us send %d datagrams", seq, after-before)
		}
	}
	y.SetReadDeadline(time.Time{})
	exchange(t, x, y, 3)
}

// A read deadline set before the implicit handshake still applies to the
// Read that ran it.
func TestDeadlineSurvivesHandshake(t *testing.T) {
	a, b := pipe()
	cfg := &Config{Certificates: []tls.Certificate{ecdsaCert(t)}, InsecureSkipVerify: true}
	x, y := Client(a, cfg), Server(b, cfg)
	go y.Handshake()
	x.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	done := make(chan error, 1)
	go func() { _, err := x.Read(make([]byte, 10)); done <- err }()
	select {
	case err := <-done:
		var ne net.Error
		if !errors.As(err, &ne) || !ne.Timeout() {
			t.Fatalf("err %v", err)
		}
	case <-time.After(testutil.Scale(5 * time.Second)):
		t.Fatal("Read ignored the deadline set before the handshake")
	}
	if !x.ConnectionState().ExtendedMasterSecret {
		t.Fatal("handshake did not complete")
	}
}

// The handshake itself gives up at the caller's read deadline.
func TestHandshakeHonoursDeadline(t *testing.T) {
	a, _ := pipe()
	x := Client(a, &Config{InsecureSkipVerify: true})
	x.SetDeadline(time.Now().Add(300 * time.Millisecond))
	start := time.Now()
	err := x.Handshake()
	var ne net.Error
	if !errors.As(err, &ne) || !ne.Timeout() || time.Since(start) > testutil.Scale(3*time.Second) {
		t.Fatalf("err %v after %v", err, time.Since(start))
	}
}

func TestConfigSuitesFiltered(t *testing.T) {
	c := &Config{CipherSuites: []uint16{0x1301, TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256, 0xc013}}
	if got := c.suites(); len(got) != 1 || got[0] != TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256 {
		t.Fatalf("suites %x", got)
	}
}

func TestExporterBadLength(t *testing.T) {
	a, b := pipe()
	cfg := &Config{Certificates: []tls.Certificate{ecdsaCert(t)}, InsecureSkipVerify: true}
	x, _ := handshakePair(t, cfg, cfg, a, b)
	cs := x.ConnectionState()
	if _, err := cs.ExportKeyingMaterial("EXTRACTOR-test", nil, -1); err == nil {
		t.Fatal("negative length accepted")
	}
}

// Verification failures keep their cause.
func TestVerifyErrorCause(t *testing.T) {
	a, b := pipe()
	server := Server(b, &Config{Certificates: []tls.Certificate{ecdsaCert(t)}})
	go server.Handshake()
	client := Client(a, &Config{ServerName: "dtls.test", RootCAs: x509.NewCertPool()})
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(5*time.Second, 20*time.Second))
	defer cancel()
	err := client.HandshakeContext(ctx)
	var ua x509.UnknownAuthorityError
	var al *Alert
	if !errors.As(err, &ua) || !errors.As(err, &al) || al.Description != alertBadCertificate {
		t.Fatalf("err %v", err)
	}
}
