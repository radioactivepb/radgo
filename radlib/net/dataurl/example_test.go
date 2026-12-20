package dataurl_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/net/dataurl"
)

// Parse follows the Fetch Standard's data: URL processor.
func Example() {
	d, err := dataurl.Parse("data:text/plain;charset=utf-8;base64,aGVsbG8gd29ybGQ=")
	if err != nil {
		panic(err)
	}
	fmt.Println(d.MIMEType, string(d.Body))

	d, _ = dataurl.Parse("data:,a%20b")
	fmt.Println(d.MIMEType, string(d.Body))
	// Output:
	// text/plain;charset=utf-8 hello world
	// text/plain;charset=US-ASCII a b
}
