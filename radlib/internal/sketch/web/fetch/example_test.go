package fetch_test

import (
	"fmt"
	"net/http"

	"git.radon.win/radon/radgo/radlib/internal/sketch/web/fetch"
)

// ParseAllowList and ParseMaxAge read the CORS headers of a preflight
// response as the Fetch Standard says; IsBadPort checks a URL's port.
func Example() {
	h := http.Header{}
	h.Add("Access-Control-Allow-Methods", "GET, PUT,, DELETE")
	h.Add("Access-Control-Max-Age", "600")

	methods, ok := fetch.ParseAllowList(h.Values("Access-Control-Allow-Methods"))
	fmt.Println(methods, ok)
	maxAge, ok := fetch.ParseMaxAge(h.Values("Access-Control-Max-Age"))
	fmt.Println(maxAge, ok)

	_, ok = fetch.ParseAllowList([]string{"GET, not a token"})
	fmt.Println(ok)
	fmt.Println(fetch.IsBadPort(22), fetch.IsBadPort(443))
	// Output:
	// [GET PUT DELETE] true
	// 600 true
	// false
	// true false
}
