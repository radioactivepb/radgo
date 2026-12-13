package idna_test

import (
	"errors"
	"fmt"

	"git.radon.win/radon/radlib-go/v2/net/idna"
)

// ToASCII maps a name (case folding, width folding, normalization) and
// encodes its non-ASCII labels as Punycode; ToUnicode reverses it. The
// WHATWG profile gives what browsers put on the wire.
func Example() {
	for _, name := range []string{"Bücher.example", "faß.de", "ＥＸＡＭＰＬＥ.com"} {
		a, err := idna.WHATWG.ToASCII(name)
		if err != nil {
			panic(err)
		}
		fmt.Println(a)
	}
	u, _ := idna.WHATWG.ToUnicode("xn--bcher-kva.example")
	fmt.Println(u)
	// Output:
	// xn--bcher-kva.example
	// xn--fa-hia.de
	// example.com
	// bücher.example
}

// The Lookup profile applies every UTS #46 check, so it refuses names that
// the URL Standard lets through. The result still comes back, with an
// *Error listing the UTS #46 status codes.
func ExampleProfile_ToASCII() {
	fmt.Println(idna.WHATWG.ToASCII("a_b.example"))

	s, err := idna.Lookup.ToASCII("a_b.example")
	var e *idna.Error
	if errors.As(err, &e) {
		fmt.Println(s, e.Codes)
	}
	// Output:
	// a_b.example <nil>
	// a_b.example [U1]
}
