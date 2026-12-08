package http3_test

import (
	"fmt"
	"io"
	"net/http"

	"git.radon.win/radon/radlib-go/net/http3"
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
