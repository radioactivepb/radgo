package altsvc_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/net/altsvc"
)

// Format serializes parsed services back into a header value, for
// example when a proxy rewrites the Alt-Svc header it forwards.
func ExampleFormat() {
	services, _, err := altsvc.Parse(`h3=":443"; ma=3600, h2=":8443"`)
	if err != nil {
		panic(err)
	}
	fmt.Println(altsvc.Format(services))
	// Output:
	// h3=":443"; ma=3600, h2=":8443"
}
