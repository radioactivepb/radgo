package mimesniff_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/net/mimesniff"
)

// SetParam adds or replaces a parameter; String serializes the type as an
// HTTP header value would carry it.
func ExampleMIMEType_SetParam() {
	m, ok := mimesniff.ParseMIMEType("text/plain")
	if !ok {
		panic("bad MIME type")
	}
	m.SetParam("charset", "utf-8")
	fmt.Println(m)
	fmt.Println(m.Minimize(nil))
	// Output:
	// text/plain;charset=utf-8
	// text/plain
}
