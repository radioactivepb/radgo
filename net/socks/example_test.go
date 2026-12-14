package socks_test

import (
	"net/http"
	"net/url"

	"git.radon.win/radon/radlib-go/net/socks"
)

// Route an http.Client through a SOCKS5 proxy that resolves names.
func Example() {
	u, _ := url.Parse("socks5h://127.0.0.1:1080")
	d := &socks.Dialer{Proxy: u}
	client := &http.Client{Transport: &http.Transport{DialContext: d.DialContext}}
	_ = client
}
