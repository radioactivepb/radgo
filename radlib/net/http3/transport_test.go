package http3

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/net/altsvc"
)

func TestRequestFields(t *testing.T) {
	req, _ := http.NewRequest("POST", "https://example.com:443/a/b?q=1", strings.NewReader("hi"))
	req.Header.Set("User-Agent", "radlib")
	req.Header.Set("Connection", "keep-alive, X-Hop")
	req.Header.Set("X-Hop", "1")
	req.Header.Set("Transfer-Encoding", "chunked")
	req.Header.Set("TE", "gzip")
	req.Header.Add("Accept", "a")
	req.Header.Add("Accept", "b")
	got, err := requestFields(req)
	if err != nil {
		t.Fatal(err)
	}
	want := []HeaderField{
		{Name: ":method", Value: "POST"}, {Name: ":scheme", Value: "https"}, {Name: ":authority", Value: "example.com"}, {Name: ":path", Value: "/a/b?q=1"},
		{Name: "accept", Value: "a"}, {Name: "accept", Value: "b"}, {Name: "user-agent", Value: "radlib"},
		{Name: "content-length", Value: "2"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
	req.Header.Set("X-Bad", "a\r\nb: c")
	if _, err := requestFields(req); err == nil {
		t.Fatal("expected error for CRLF in value")
	}
}

type fakeBody struct{ io.Reader }

func (fakeBody) Close() error { return nil }

func TestResponseConversion(t *testing.T) {
	req, _ := http.NewRequest("GET", "https://example.com/", nil)
	r := &Response{Status: 200, Fields: []HeaderField{{Name: "content-length", Value: "5"}, {Name: "trailer", Value: "x-sum"}, {Name: "set-cookie", Value: "a=1"}, {Name: "set-cookie", Value: "b=2"}}}
	resp := toHTTPResponse(req, r, fakeBody{strings.NewReader("hello")}, func() []HeaderField { return []HeaderField{{Name: "x-sum", Value: "9"}} }, nil)
	if resp.StatusCode != 200 || resp.ContentLength != 5 || resp.ProtoMajor != 3 || len(resp.Header["Set-Cookie"]) != 2 {
		t.Fatalf("%+v", resp)
	}
	if _, ok := resp.Trailer["X-Sum"]; !ok {
		t.Fatal("declared trailer missing before body read")
	}
	b, _ := io.ReadAll(resp.Body)
	if string(b) != "hello" || resp.Trailer.Get("X-Sum") != "9" {
		t.Fatalf("%q %v", b, resp.Trailer)
	}
}

type fakeH3 struct {
	calls atomic.Int32
	fail  bool
	addr  string
}

func (f *fakeH3) RoundTripAlt(req *http.Request, addr string) (*http.Response, error) {
	f.calls.Add(1)
	f.addr = addr
	if f.fail {
		return nil, &DialError{errors.New("udp blocked")}
	}
	return &http.Response{StatusCode: 200, ProtoMajor: 3, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("h3")), Request: req}, nil
}

func TestAltSvcTransport(t *testing.T) {
	var base atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		base.Add(1)
		w.Header().Set("Alt-Svc", `h3=":4433"; ma=3600`)
		fmt.Fprint(w, "base")
	}))
	defer srv.Close()
	now := time.Unix(1e9, 0)
	h3 := &fakeH3{}
	tr := &AltSvcTransport{Base: srv.Client().Transport, H3: h3, Cache: &altsvc.Cache{}, Now: func() time.Time { return now }}
	c := &http.Client{Transport: tr}
	get := func() string {
		resp, err := c.Get(srv.URL + "/x")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return string(b)
	}
	if got := get(); got != "base" {
		t.Fatalf("first request: %q", got)
	}
	if got := get(); got != "h3" || h3.addr != "127.0.0.1:4433" {
		t.Fatalf("second request: %q via %q", got, h3.addr)
	}
	h3.fail = true
	if got := get(); got != "base" {
		t.Fatalf("fallback: %q", got)
	}
	n := h3.calls.Load()
	if got := get(); got != "base" || h3.calls.Load() != n {
		t.Fatal("broken alternative was retried immediately")
	}
	now = now.Add(6 * time.Minute)
	h3.fail = false
	if got := get(); got != "h3" {
		t.Fatalf("after backoff: %q", got)
	}
	if base.Load() != 3 {
		t.Fatalf("base saw %d requests", base.Load())
	}
}

// TestLiveTransport fetches H3_TEST_URL through net/http.Client.
func TestLiveTransport(t *testing.T) {
	u := os.Getenv("H3_TEST_URL")
	if u == "" {
		t.Skip("H3_TEST_URL not set")
	}
	tr := &Transport{}
	defer tr.CloseIdleConnections()
	c := &http.Client{Transport: tr, Timeout: 20 * time.Second}
	for i := 0; i < 3; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(20*time.Second, 80*time.Second))
		req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
		resp, err := c.Do(req)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		n, err := io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		cancel()
		if err != nil || resp.ProtoMajor != 3 {
			t.Fatalf("read %d: %v proto %d", n, err, resp.ProtoMajor)
		}
		if resp.TLS == nil || resp.TLS.NegotiatedProtocol != "h3" || len(resp.TLS.PeerCertificates) == 0 {
			t.Fatalf("TLS state %+v", resp.TLS)
		}
		t.Logf("%s: %d, %d bytes", u, resp.StatusCode, n)
	}
}
