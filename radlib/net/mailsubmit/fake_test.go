package mailsubmit

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"io"
	"math/big"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// The fake server runs a script, one per test, on 127.0.0.1. A script
// reads what the client sends with expect and answers with send; a
// mismatch fails the test and ends the script.

var (
	certOnce sync.Once
	srvTLS   *tls.Config
	certPool *x509.CertPool
	certDER  []byte
	certKey  *ecdsa.PrivateKey
)

// testCert returns a server TLS configuration for 127.0.0.1 and
// smtp.test, and a pool that trusts it.
func testCert(t *testing.T) (*tls.Config, *x509.CertPool) {
	t.Helper()
	certOnce.Do(func() {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			panic(err)
		}
		tmpl := &x509.Certificate{
			SerialNumber: big.NewInt(1),
			Subject:      pkix.Name{CommonName: "smtp.test"},
			NotBefore:    time.Now().Add(-time.Hour),
			NotAfter:     time.Now().Add(24 * time.Hour),
			DNSNames:     []string{"smtp.test"},
			IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
			KeyUsage:     x509.KeyUsageDigitalSignature,
			ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
		if err != nil {
			panic(err)
		}
		certDER, certKey = der, key
		cert, _ := x509.ParseCertificate(der)
		certPool = x509.NewCertPool()
		certPool.AddCert(cert)
		srvTLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	})
	return srvTLS, certPool
}

type stop struct{}

// sconn is the server side of one connection.
type sconn struct {
	t *testing.T
	c net.Conn
	r *bufio.Reader
}

func (s *sconn) fail(format string, args ...any) {
	s.t.Helper()
	s.t.Errorf("server: "+format, args...)
	panic(stop{})
}

// send writes each line with CRLF, all in one write.
func (s *sconn) send(lines ...string) {
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(l + "\r\n")
	}
	s.raw(b.String())
}

func (s *sconn) raw(data string) {
	if _, err := io.WriteString(s.c, data); err != nil {
		s.fail("write: %v", err)
	}
}

func (s *sconn) line() string {
	s.t.Helper()
	l, err := s.r.ReadString('\n')
	if err != nil {
		s.fail("read: %v (got %q)", err, l)
	}
	if !strings.HasSuffix(l, "\r\n") {
		s.fail("line without CRLF: %q", l)
	}
	return strings.TrimSuffix(l, "\r\n")
}

// expect reads one line and checks it equals want, or starts with want
// without its final "*".
func (s *sconn) expect(want string) string {
	s.t.Helper()
	l := s.line()
	if p, ok := strings.CutSuffix(want, "*"); ok {
		if !strings.HasPrefix(l, p) {
			s.fail("got %q, want %q", l, want)
		}
	} else if l != want {
		s.fail("got %q, want %q", l, want)
	}
	return l
}

// greet sends the greeting and answers EHLO with the extensions.
func (s *sconn) greet(ext ...string) {
	s.send("220 smtp.test ESMTP fake")
	s.ehlo(ext...)
}

func (s *sconn) ehlo(ext ...string) {
	s.expect("EHLO localhost")
	lines := []string{"smtp.test greets you"}
	lines = append(lines, ext...)
	var out []string
	for i, l := range lines {
		sep := "-"
		if i == len(lines)-1 {
			sep = " "
		}
		out = append(out, "250"+sep+l)
	}
	s.send(out...)
}

// startTLS answers STARTTLS and runs the handshake.
func (s *sconn) startTLS() {
	s.expect("STARTTLS")
	s.send("220 2.0.0 go ahead")
	s.handshake()
}

func (s *sconn) handshake() {
	cfg, _ := testCert(s.t)
	tc := tls.Server(s.c, cfg)
	if err := tc.Handshake(); err != nil {
		s.fail("handshake: %v", err)
	}
	s.c = tc
	s.r = bufio.NewReader(tc)
}

// data reads message data up to the final ".", and returns it as sent
// (dot-stuffed, CRLF).
func (s *sconn) data() string {
	var b strings.Builder
	for {
		l := s.line()
		if l == "." {
			return b.String()
		}
		b.WriteString(l + "\r\n")
	}
}

// eof reads until the client closes, and returns what came.
func (s *sconn) eof() string {
	b, _ := io.ReadAll(s.r)
	return string(b)
}

// serve starts a server that runs script on one connection, and returns
// its address. The test waits for the script at its end.
func serve(t *testing.T, script func(s *sconn)) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		c, err := ln.Accept()
		ln.Close()
		if err != nil {
			t.Errorf("accept: %v", err)
			return
		}
		s := &sconn{t: t, c: c, r: bufio.NewReader(c)}
		defer func() { s.c.Close() }()
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(stop); !ok {
					panic(r)
				}
			}
		}()
		c.SetDeadline(time.Now().Add(20 * time.Second))
		script(s)
	}()
	t.Cleanup(func() {
		ln.Close()
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			t.Error("server script did not finish")
		}
	})
	return ln.Addr().String()
}

// tlsOpts returns Options that trust the test certificate.
func tlsOpts(t *testing.T, mode TLSMode) *Options {
	_, pool := testCert(t)
	return &Options{TLS: mode, TLSConfig: &tls.Config{RootCAs: pool}}
}

// logger records OnCommand and OnReply lines.
type logger struct {
	mu    sync.Mutex
	lines []string
}

func (l *logger) hook(prefix string) func(string) {
	return func(s string) {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.lines = append(l.lines, prefix+s)
	}
}

func (l *logger) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

func errIs(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("got error %v, want %v", err, want)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
