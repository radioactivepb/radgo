package doh_test

import (
	"context"
	"fmt"
	"net"
	"net/http"

	"git.radon.win/radon/radgo/radlib/net/doh"
)

func Example() {
	r := &doh.Resolver{URL: doh.Cloudflare}
	ips, err := r.LookupIP(context.Background(), "example.com")
	if err != nil {
		panic(err)
	}
	fmt.Println(ips)

	// Or make every lookup of an http.Client go over HTTPS.
	dialer := &net.Dialer{Resolver: r.NetResolver()}
	client := &http.Client{Transport: &http.Transport{DialContext: dialer.DialContext}}
	_ = client
}
