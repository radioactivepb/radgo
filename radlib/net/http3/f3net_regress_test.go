package http3

import (
	"bufio"
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

type f3Body struct{ io.Reader }

func (f3Body) Close() error { return nil }

// Regression test for #368; the text below describes the bug it caught.
// A HEAD response over HTTP/3 reports ContentLength 0 although the server
// sent Content-Length; net/http (HTTP/1.1 and HTTP/2) reports the field's
// value, which is how callers learn a resource's size.
func TestHeadContentLength(t *testing.T) {
	// What net/http does.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "12345")
	}))
	defer srv.Close()
	hr, err := http.Head(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	hr.Body.Close()
	if hr.ContentLength != 12345 {
		t.Fatalf("net/http HEAD ContentLength = %d", hr.ContentLength)
	}

	// The same response through this package.
	req := &http.Request{Method: "HEAD", URL: &url.URL{Scheme: "https", Host: "x", Path: "/"}, Header: http.Header{}}
	r := &Response{Status: 200, Fields: []HeaderField{{Name: "content-length", Value: "12345"}}}
	resp := toHTTPResponse(req, r, f3Body{strings.NewReader("")}, func() []HeaderField { return nil }, nil)
	if resp.ContentLength != hr.ContentLength {
		t.Errorf("http3 HEAD response: ContentLength = %d, net/http gives %d (Content-Length: %s)",
			resp.ContentLength, hr.ContentLength, resp.Header.Get("Content-Length"))
	}
}

// Regression test for #367; the text below describes the bug it caught.
// RFC 9114 section 4.1.2: a response whose Content-Length does not equal
// the sum of its DATA frame lengths is malformed and must be treated as a
// stream error. Nothing compares the two: a body that ends early (stream
// FIN at a frame boundary) reads as complete, and extra bytes are passed on.
// net/http reports io.ErrUnexpectedEOF for the short case in HTTP/1.1 and
// HTTP/2, and the package doc promises it "for a truncated response".
func TestContentLengthEnforced(t *testing.T) {
	req := &http.Request{Method: "GET", URL: &url.URL{Scheme: "https", Host: "x", Path: "/"}, Header: http.Header{}}
	for _, tc := range []struct {
		name, declared string
		sent           string
	}{
		{"short body", "1000", "abc"},
		{"long body", "1", "abcdef"},
	} {
		wire := append([]byte{frameData, byte(len(tc.sent))}, tc.sent...) // one DATA frame, then FIN
		body := &Body{br: bufio.NewReader(bytes.NewReader(wire)), stop: func() bool { return true }}
		r := &Response{Status: 200, Fields: []HeaderField{{Name: "content-length", Value: tc.declared}}, Body: body}
		resp := toHTTPResponse(req, r, body, func() []HeaderField { return nil }, nil)
		got, err := io.ReadAll(resp.Body)
		if err == nil {
			t.Errorf("%s: Content-Length %s, read %d bytes and a clean io.EOF; want an error", tc.name, tc.declared, len(got))
		}
	}
}
