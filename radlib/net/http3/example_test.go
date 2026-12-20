package http3_test

import (
	"fmt"
	"io"
	"net/http"
	"net/url"

	"git.radon.win/radon/radgo/radlib/net/http3"
)

// A Transport speaks HTTP/3 only.
func Example() {
	client := &http.Client{Transport: &http3.Transport{}}
	resp, err := client.Get("https://cloudflare-quic.com/")
	if err != nil {
		panic(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	fmt.Println(resp.Proto, len(b) > 0)
}

// AltSvcTransport starts on HTTP/1.1 or HTTP/2 and moves to HTTP/3 once
// a server advertises it, falling back when it can't be reached.
func ExampleAltSvcTransport() {
	client := &http.Client{Transport: &http3.AltSvcTransport{}}
	for range 2 {
		resp, err := client.Get("https://cloudflare-quic.com/")
		if err != nil {
			panic(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		fmt.Println(resp.Proto) // HTTP/2.0, then HTTP/3.0
	}
}

// RoundTrip refuses a request target that would corrupt :path before
// dialing, and turns URL.Opaque "//host/path" into the path alone.
func ExampleTransport_RoundTrip() {
	tr := &http3.Transport{}
	req := &http.Request{Method: "GET", Header: http.Header{},
		URL: &url.URL{Scheme: "https", Host: "example.com", Opaque: "/a b"}}
	_, err := tr.RoundTrip(req)
	fmt.Println(err)
	// Output:
	// http3: invalid request :path "/a b" from URL.Opaque = "/a b"
}

// Origin gives the Alt-Svc cache key for a URL host.
func ExampleOrigin() {
	fmt.Println(http3.Origin("Example.com"))
	fmt.Println(http3.Origin("example.com:8443"))
	// Output:
	// https://example.com:443
	// https://example.com:8443
}
