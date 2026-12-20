package doh_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"git.radon.win/radon/radlib-go/v2/net/doh"
)

// Look up addresses and tell a missing name from a network failure.
func ExampleResolver_LookupIP() {
	r := &doh.Resolver{URL: doh.Google, Timeout: 5 * time.Second}
	ips, err := r.LookupIP(context.Background(), "example.com")
	var de *doh.Error
	switch {
	case errors.As(err, &de) && de.NotFound:
		fmt.Println("no such name")
	case err != nil:
		log.Print(err)
	default:
		fmt.Println(ips)
	}
}

// HTTPS records carry HTTP/3 and Encrypted Client Hello hints.
func ExampleResolver_LookupHTTPS() {
	r := &doh.Resolver{URL: doh.Quad9}
	recs, err := r.LookupHTTPS(context.Background(), "example.com")
	if err != nil {
		log.Print(err)
		return
	}
	fmt.Println(len(recs), "HTTPS records")
}

// Bootstrap addresses avoid resolving the DoH server's own name; UsePOST
// sends the query in the body instead of the URL.
func ExampleResolver_NetResolver() {
	r := &doh.Resolver{
		URL:       doh.Cloudflare,
		UsePOST:   true,
		Bootstrap: []string{"1.1.1.1", "1.0.0.1"},
		CacheSize: 512,
	}
	addrs, err := r.NetResolver().LookupHost(context.Background(), "example.com")
	if err != nil {
		log.Print(err)
		return
	}
	fmt.Println(addrs)
}
