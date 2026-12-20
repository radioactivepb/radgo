package url_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/net/url"
)

// Resolve parses a reference against a base URL, as a browser does for
// links in a page.
func ExampleURL_Resolve() {
	base, _ := url.Parse("https://example.com/docs/guide/intro.html")
	for _, ref := range []string{"setup.html", "../api/", "/root.css", "https://cdn.example.net/x.js"} {
		u, err := base.Resolve(ref)
		if err != nil {
			panic(err)
		}
		fmt.Println(u.Href())
	}
	// Output:
	// https://example.com/docs/guide/setup.html
	// https://example.com/docs/api/
	// https://example.com/root.css
	// https://cdn.example.net/x.js
}
