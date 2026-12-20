package altsvc_test

import (
	"fmt"
	"time"

	"git.radon.win/radon/radgo/radlib/net/altsvc"
)

// An Alt-Svc response header advertises HTTP/3; the Cache remembers it
// per origin until it expires.
func Example() {
	hdr := `h3=":443"; ma=86400, h3-29=":8443"`
	services, clear, err := altsvc.Parse(hdr)
	fmt.Println(len(services), services[0].Protocol, services[0].Port, services[0].MaxAge, clear, err)

	var c altsvc.Cache
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c.Store("https://example.com:443", hdr, now)
	for _, e := range c.Lookup("https://example.com:443", "h3", now.Add(time.Hour)) {
		fmt.Println(e.Protocol, e.Port)
	}
	// Output:
	// 2 h3 443 24h0m0s false <nil>
	// h3 443
}
