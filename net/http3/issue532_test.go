package http3

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// requestFields sent req.Method and req.Host (or the URL's host) as
// ":method" and ":authority" unchecked. net/http refuses a method that is
// not a token and a Host with bytes no host has; so must this (#532).
func TestIssue532MethodAndAuthorityChecked(t *testing.T) {
	mk := func(method, host string) *http.Request {
		req, err := http.NewRequest("GET", "https://example.com/", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Method, req.Host = method, host
		return req
	}
	for _, m := range []string{
		"GET /admin HTTP/1.1\r\nx: y", "GET\r\n", "GE T", "GET\x00", "GET\t", "G\x7fT", "G(T", "GET:", "GET/", "G@T", "G\"T", "GÉT", "\n",
	} {
		if f, err := requestFields(mk(m, "")); err == nil || !strings.Contains(err.Error(), "invalid method") {
			t.Errorf("method %q: fields %v, error %v; want an invalid method error", m, f, err)
		}
	}
	for _, m := range []string{"GET", "get", "PROPFIND", "M-SEARCH", "X_1.2!#$%&'*+^`|~", "CONNECT"} {
		f, err := requestFields(mk(m, ""))
		if err != nil || f[0] != (HeaderField{Name: ":method", Value: m}) {
			t.Errorf("method %q: %v, %v", m, f, err)
		}
	}
	for _, h := range []string{
		"example.com\r\nx-injected: 1", "example.com\n", "example.com\r", "exa mple.com", "example.com\x00", "example.com\t",
		"example.com\x7f", "example.com/path", "example.com?q", "example.com#f", "user@example.com", "example.com\\evil.test",
		"exa\"mple.com", "<example.com>", "ex{am}ple.com", "bücher.example", "example.com|x", "example.com^", "exa`mple.com",
	} {
		for _, method := range []string{"GET", "CONNECT"} {
			if f, err := requestFields(mk(method, h)); err == nil || !strings.Contains(err.Error(), "invalid Host") {
				t.Errorf("%s with Host %q: fields %v, error %v; want an invalid Host error", method, h, f, err)
			}
		}
	}
	for _, h := range []string{
		"example.com", "EXAMPLE.com:8443", "127.0.0.1", "[::1]", "[::1]:8443", "[fe80::1%25eth0]:443", "xn--bcher-kva.example",
		"a_b-c.d~e", "sub!$&'()*+,;=.example",
	} {
		f, err := requestFields(mk("GET", h))
		want := strings.TrimSuffix(h, ":443")
		if err != nil || f[2] != (HeaderField{Name: ":authority", Value: want}) {
			t.Errorf("Host %q: %v, %v", h, f, err)
		}
	}
	// The URL's host is checked the same way when there is no Host.
	req := mk("GET", "")
	req.URL = &url.URL{Scheme: "https", Host: "example.com\r\nx: y", Path: "/"}
	if f, err := requestFields(req); err == nil || !strings.Contains(err.Error(), "invalid Host") {
		t.Errorf("URL host with CR LF: fields %v, error %v", f, err)
	}
}

// The Transport returns the error before it dials, and closes the body.
func TestIssue532TransportRefuses(t *testing.T) {
	for _, set := range []func(*http.Request){
		func(r *http.Request) { r.Host = "example.com\r\nx-injected: 1" },
		func(r *http.Request) { r.Method = "GET /admin HTTP/1.1\r\nx: y" },
	} {
		body := &trackBody{Reader: strings.NewReader("data")}
		req, err := http.NewRequest("POST", "https://example.com/", body)
		if err != nil {
			t.Fatal(err)
		}
		set(req)
		tr := &Transport{}
		resp, err := tr.RoundTrip(req)
		if err == nil || !strings.Contains(err.Error(), "http3: invalid") {
			t.Fatalf("RoundTrip: %v, %v; want an http3: invalid ... error", resp, err)
		}
		if !body.closed {
			t.Error("request body not closed")
		}
		tr.CloseIdleConnections()
	}
}
