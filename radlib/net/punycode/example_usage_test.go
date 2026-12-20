package punycode_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/net/punycode"
)

// Options.MaxLength bounds the label length that Encode and Decode accept.
func ExampleOptions_Encode() {
	strict := punycode.Options{MaxLength: 8}
	_, err := strict.Encode("münchen-straße")
	fmt.Println(err != nil)

	enc, _ := punycode.Encode("münchen")
	fmt.Println(enc)
	// Output:
	// true
	// mnchen-3ya
}
