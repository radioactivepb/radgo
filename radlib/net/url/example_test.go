package url_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/net/url"
)

// Parse follows the WHATWG URL Standard, as browsers do, unlike the
// standard library's net/url (RFC 3986).
func Example() {
	u, err := url.Parse("HTTPS://user@EXAMPLE.com:443/a/./b/../c?q=1#top")
	if err != nil {
		panic(err)
	}
	fmt.Println(u.Href())
	fmt.Println(u.Origin(), u.Hostname(), u.Port, u.Pathname())

	rel, _ := url.ParseRef("../d?x", u)
	fmt.Println(rel.Href())

	idn, _ := url.Parse("http://bücher.example/")
	fmt.Println(idn.Hostname())
	// Output:
	// https://user@example.com/a/c?q=1#top
	// https://example.com example.com -1 /a/c
	// https://user@example.com/d?x
	// xn--bcher-kva.example
}
