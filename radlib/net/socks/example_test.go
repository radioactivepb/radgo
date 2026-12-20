package socks_test

import (
	"log"
	"net/http"
	"net/url"

	"git.radon.win/radon/radgo/radlib/net/socks"
)

// Route an http.Client through a SOCKS5 proxy that resolves names.
func Example() {
	u, err := url.Parse("socks5h://127.0.0.1:1080")
	if err != nil {
		log.Fatal(err)
	}
	d, err := socks.NewDialer(u, nil)
	if err != nil {
		log.Fatal(err)
	}
	client := &http.Client{Transport: &http.Transport{DialContext: d.DialContext}}
	_ = client // client.Get("https://example.com/") now goes through the proxy
}
