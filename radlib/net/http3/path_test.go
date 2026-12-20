package http3

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func fieldValue(fs []HeaderField, name string) (string, bool) {
	for _, f := range fs {
		if f.Name == name {
			return f.Value, true
		}
	}
	return "", false
}

func TestRequestPath(t *testing.T) {
	mk := func(method, rawURL, opaque string) *http.Request {
		req, err := http.NewRequest(method, rawURL, nil)
		if err != nil {
			t.Fatal(err)
		}
		if opaque != "" {
			req.URL.Opaque = opaque
			req.URL.Path, req.URL.RawPath, req.URL.RawQuery = "", "", ""
		}
		return req
	}
	tests := []struct {
		name, method, url, opaque, want string
	}{
		{"plain", "GET", "https://x/a/b", "", "/a/b"},
		{"query kept", "GET", "https://x/a?q=1&r=%20", "", "/a?q=1&r=%20"},
		{"bare query", "GET", "https://x/?", "", "/?"},
		{"empty path", "GET", "https://x", "", "/"},
		{"double slash path", "GET", "https://x//a/b", "", "//a/b"},
		{"double slash host-like path", "GET", "https://x//evil.example/p", "", "//evil.example/p"},
		{"opaque origin-form", "GET", "https://x/", "/a%2fb|c?q", "/a%2fb|c?q"},
		{"opaque network-path", "GET", "https://x/", "//x/a%2fb?q=1", "/a%2fb?q=1"},
		{"opaque network-path double slash", "GET", "https://x/", "//x//evil.example/p", "//evil.example/p"},
		{"opaque network-path port", "GET", "https://x:8443/", "//x:8443/p", "/p"},
		{"opaque absolute", "GET", "https://x/", "https://x/p?q", "/p?q"},
		{"asterisk", "OPTIONS", "https://x/", "*", "*"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fs, err := requestFields(mk(tt.method, tt.url, tt.opaque))
			if err != nil {
				t.Fatal(err)
			}
			if got, _ := fieldValue(fs, ":path"); got != tt.want {
				t.Fatalf(":path = %q, want %q", got, tt.want)
			}
			if got, _ := fieldValue(fs, ":authority"); got != mk(tt.method, tt.url, "").URL.Host {
				t.Fatalf(":authority = %q", got)
			}
		})
	}
}

func TestRequestPathInvalid(t *testing.T) {
	tests := []struct {
		name, method string
		u            *url.URL
	}{
		{"opaque other host", "GET", &url.URL{Scheme: "https", Host: "x", Opaque: "//evil.example/p"}},
		{"opaque relative", "GET", &url.URL{Scheme: "https", Host: "x", Opaque: "a/b"}},
		{"opaque space", "GET", &url.URL{Scheme: "https", Host: "x", Opaque: "/a b"}},
		{"opaque CR", "GET", &url.URL{Scheme: "https", Host: "x", Opaque: "/a\r\nx: y"}},
		{"opaque NUL", "GET", &url.URL{Scheme: "https", Host: "x", Opaque: "/a\x00"}},
		{"opaque DEL", "GET", &url.URL{Scheme: "https", Host: "x", Opaque: "/a\x7f"}},
		{"opaque tab after strip", "GET", &url.URL{Scheme: "https", Host: "x", Opaque: "//x/a\tb"}},
		{"query space", "GET", &url.URL{Scheme: "https", Host: "x", Path: "/a", RawQuery: "a b"}},
		{"asterisk not OPTIONS", "GET", &url.URL{Scheme: "https", Host: "x", Opaque: "*"}},
		// HTTP/2 parity: the prefix stripped is scheme://Host exactly, so
		// a default port in Host must also appear in Opaque.
		{"opaque host without port", "GET", &url.URL{Scheme: "https", Host: "x:443", Opaque: "//x/p"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &http.Request{Method: tt.method, URL: tt.u, Header: http.Header{}}
			if fs, err := requestFields(req); err == nil {
				p, _ := fieldValue(fs, ":path")
				t.Fatalf("no error, :path %q", p)
			}
		})
	}
}

func TestExtendedConnect(t *testing.T) {
	req := &http.Request{Method: "CONNECT", URL: &url.URL{Scheme: "https", Host: "x", Path: "/chat"}, Header: http.Header{":protocol": {"websocket"}}}
	_, err := requestFields(req)
	if err == nil || err.Error() != "http3: extended CONNECT not supported" {
		t.Fatalf("err = %v", err)
	}
}

func TestRequestPathConnect(t *testing.T) {
	req := &http.Request{Method: "CONNECT", URL: &url.URL{Host: "x:443", Opaque: "a b"}, Host: "x:443", Header: http.Header{}}
	fs, err := requestFields(req)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{":path", ":scheme"} {
		if _, ok := fieldValue(fs, name); ok {
			t.Fatalf("CONNECT has %s", name)
		}
	}
	if a, _ := fieldValue(fs, ":authority"); a != "x" {
		t.Fatalf(":authority = %q", a)
	}
}

// handshakeState runs a real TLS 1.3 handshake negotiating "h3" and
// returns the client's view, as the QUIC connection would report it.
func handshakeState(t *testing.T) tls.ConnectionState {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "example.com"},
		DNSNames: []string{"example.com"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	srv := tls.Server(b, &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, NextProtos: []string{"h3"}})
	go srv.Handshake()
	cli := tls.Client(a, &tls.Config{ServerName: "example.com", InsecureSkipVerify: true, NextProtos: []string{"h3"}, MinVersion: tls.VersionTLS13})
	if err := cli.Handshake(); err != nil {
		t.Fatal(err)
	}
	return cli.ConnectionState()
}

func TestResponseTLS(t *testing.T) {
	cs := handshakeState(t)
	req, _ := http.NewRequest("GET", "https://example.com/", nil)
	r := &Response{Status: 200}
	resp := toHTTPResponse(req, r, fakeBody{strings.NewReader("")}, func() []HeaderField { return nil }, &cs)
	io.Copy(io.Discard, resp.Body)
	if resp.TLS == nil {
		t.Fatal("resp.TLS is nil")
	}
	if resp.TLS.NegotiatedProtocol != "h3" || !resp.TLS.HandshakeComplete || len(resp.TLS.PeerCertificates) != 1 ||
		resp.TLS.PeerCertificates[0].Subject.CommonName != "example.com" || resp.TLS.Version != tls.VersionTLS13 {
		t.Fatalf("TLS state %+v", resp.TLS)
	}
}

func FuzzRequestPath(f *testing.F) {
	for _, s := range []string{"/a", "//x/p", "//evil/p", "https://x/p", "*", "/a b", "a/b", "/a%2fb|c?q", "//x//y", ""} {
		f.Add("GET", s)
	}
	f.Add("OPTIONS", "*")
	f.Fuzz(func(t *testing.T, method, opaque string) {
		req := &http.Request{Method: method, URL: &url.URL{Scheme: "https", Host: "x", Opaque: opaque}, Header: http.Header{}}
		fs, err := requestFields(req)
		if err != nil || method == "CONNECT" {
			return
		}
		p, ok := fieldValue(fs, ":path")
		if !ok || !validPseudoPath(p, method) || strings.ContainsAny(p, " \t\r\n\x00\x7f") {
			t.Fatalf("method %q opaque %q: bad :path %q", method, opaque, p)
		}
		if p != "*" && p[0] != '/' {
			t.Fatalf(":path %q", p)
		}
		if p[0] == '/' && !cleanTarget(p) {
			t.Fatalf(":path %q has a CTL, SP or DEL", p)
		}
	})
}

func cleanTarget(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c <= ' ' || c == 0x7f {
			return false
		}
	}
	return true
}

// FuzzRequestPathOriginForm checks that a clean origin-form Opaque is
// accepted and sent unchanged.
func FuzzRequestPathOriginForm(f *testing.F) {
	for _, s := range []string{"/", "/a", "/a%2fb|c?q", "/?", "/a?b=%20", "/a/../b", "/;x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, opaque string) {
		if !strings.HasPrefix(opaque, "/") || strings.HasPrefix(opaque, "//") || !cleanTarget(opaque) {
			return
		}
		req := &http.Request{Method: "GET", URL: &url.URL{Scheme: "https", Host: "x", Opaque: opaque}, Header: http.Header{}}
		fs, err := requestFields(req)
		if err != nil {
			t.Fatalf("opaque %q rejected: %v", opaque, err)
		}
		if p, _ := fieldValue(fs, ":path"); p != opaque {
			t.Fatalf("opaque %q sent as %q", opaque, p)
		}
	})
}
