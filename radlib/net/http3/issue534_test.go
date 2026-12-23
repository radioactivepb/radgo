package http3

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/altsvc"
)

// A non-ASCII Host was refused (#532); net/http converts it to its ASCII
// (Punycode) form with IDNA, and so does requestFields now (#534).
func TestIssue534UnicodeHostPunycode(t *testing.T) {
	for _, c := range []struct{ host, want string }{
		{"bücher.example", "xn--bcher-kva.example"},
		{"Bücher.EXAMPLE", "xn--bcher-kva.example"},
		{"bücher.example:8443", "xn--bcher-kva.example:8443"},
		{"bücher.example:443", "xn--bcher-kva.example"},
		{"日本.jp", "xn--wgv71a.jp"},
		{"bücher.example.", "xn--bcher-kva.example."}, // fully qualified
		{"bücher.example.:8443", "xn--bcher-kva.example.:8443"},
		{"EXAMPLE.com", "EXAMPLE.com"}, // all-ASCII hosts are untouched
		{"[::1]:8443", "[::1]:8443"},
	} {
		for _, method := range []string{"GET", "CONNECT"} {
			req, err := http.NewRequest(method, "https://example.com/", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Host = c.host
			f, err := requestFields(req)
			if err != nil {
				t.Errorf("%s Host %q: %v", method, c.host, err)
				continue
			}
			i := 2
			if method == "CONNECT" {
				i = 1
			}
			if f[i] != (HeaderField{Name: ":authority", Value: c.want}) {
				t.Errorf("%s Host %q: field %v, want :authority %q", method, c.host, f[i], c.want)
			}
		}
	}
	// The URL's host is converted the same way when there is no Host.
	req := &http.Request{Method: "GET", URL: &url.URL{Scheme: "https", Host: "bücher.example", Path: "/"}, Header: http.Header{}}
	if f, err := requestFields(req); err != nil || f[2].Value != "xn--bcher-kva.example" {
		t.Errorf("URL host: %v, %v", f, err)
	}
}

// What IDNA refuses is still refused, and a converted host must still
// pass the byte check.
func TestIssue534InvalidUnicodeHostRefused(t *testing.T) {
	for _, h := range []string{
		"bü cher.example", "bü/cher.example", "bü@x.example", "bü\r\nx-injected: 1", "-bü.example", "bü\u200d.example",
		"\xff.example", "bü:cher:x", "[::1]ü",
	} {
		req, err := http.NewRequest("GET", "https://example.com/", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = h
		if f, err := requestFields(req); err == nil || !strings.Contains(err.Error(), "invalid Host") {
			t.Errorf("Host %q: fields %v, error %v; want an invalid Host error", h, f, err)
		}
	}
}

// The Transport dials and names the TLS server by the ASCII form of a
// Unicode URL host, as net/http does, and refuses one IDNA refuses before
// dialing.
func TestIssue534TransportDialsPunycode(t *testing.T) {
	var gotName, gotAddr string
	errDial := errors.New("no dial in tests")
	tr := &Transport{dialConn: func(ctx context.Context, serverName, addr string) (h3Conn, error) {
		gotName, gotAddr = serverName, addr
		return nil, errDial
	}}
	defer tr.CloseIdleConnections()
	req, err := http.NewRequest("GET", "https://bücher.example:8443/", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tr.RoundTrip(req); !errors.Is(err, errDial) {
		t.Fatalf("RoundTrip: %v, want the dial error", err)
	}
	if gotName != "xn--bcher-kva.example" || gotAddr != "xn--bcher-kva.example:8443" {
		t.Errorf("dialed %q at %q, want xn--bcher-kva.example at xn--bcher-kva.example:8443", gotName, gotAddr)
	}

	// A valid ASCII Host does not cover for a URL host IDNA refuses.
	gotName = ""
	body := &trackBody{Reader: strings.NewReader("data")}
	req, err = http.NewRequest("POST", "https://example.com/", body)
	if err != nil {
		t.Fatal(err)
	}
	req.URL.Host = "-bü.example"
	req.Host = "example.com"
	if _, err := tr.RoundTrip(req); err == nil || !strings.Contains(err.Error(), "http3: invalid URL host") {
		t.Fatalf("RoundTrip: %v, want an invalid URL host error", err)
	}
	if gotName != "" {
		t.Errorf("dialed %q for a refused URL host", gotName)
	}
	if !body.closed {
		t.Error("request body not closed")
	}
}

// AltSvcTransport dials the ASCII form of a Unicode URL host for a
// same-host alternative (h3=":port").
func TestIssue534AltSvcSameHostPunycode(t *testing.T) {
	now := time.Unix(1e9, 0)
	cache := &altsvc.Cache{}
	if err := cache.Store(Origin("bücher.example"), `h3=":4433"; ma=3600`, now); err != nil {
		t.Fatal(err)
	}
	h3 := &fakeH3{}
	tr := &AltSvcTransport{H3: h3, Cache: cache, Now: func() time.Time { return now }}
	req, err := http.NewRequest("GET", "https://bücher.example/", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := tr.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if h3.addr != "xn--bcher-kva.example:4433" {
		t.Errorf("dialed %q, want xn--bcher-kva.example:4433", h3.addr)
	}
}
