package dataurl_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/net/dataurl"
)

// ForgivingBase64Decode accepts input without padding or with embedded
// whitespace, as atob() does, and rejects input no base64 length can give.
func ExampleForgivingBase64Decode() {
	b, err := dataurl.ForgivingBase64Decode("aGVs bG8")
	fmt.Println(string(b), err)

	_, err = dataurl.ForgivingBase64Decode("a")
	fmt.Println(err != nil)
	// Output:
	// hello <nil>
	// true
}
