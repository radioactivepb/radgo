package cookiejar_test

import (
	"fmt"
	"net/http"
	"net/url"

	"git.radon.win/radon/radlib-go/v2/net/cookiejar"
)

// A Jar is an http.CookieJar following RFC 6265bis (SameSite, prefixes,
// the public suffix list) that can be saved and loaded.
func Example() {
	jar := cookiejar.New(nil)
	u, _ := url.Parse("https://shop.example.com/cart")
	var ctx cookiejar.Context         // a same-site, top-level request
	jar.SetCookieHeaders(u, []string{ // Set-Cookie header values
		"session=abc123; Path=/; Secure; HttpOnly",
		"theme=dark; Domain=example.com; Max-Age=3600",
		"bad=1; Domain=com", // a public suffix: refused
	}, ctx)
	// (SetCookieString is document.cookie: it cannot set HttpOnly cookies.)

	other, _ := url.Parse("https://www.example.com/")
	fmt.Println(jar.CookieHeader(u, ctx))
	fmt.Println(jar.CookieHeader(other, ctx))

	// Use it with net/http.
	client := &http.Client{Jar: jar}
	_ = client
	// Output:
	// session=abc123; theme=dark
	// theme=dark
}
