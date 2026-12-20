package punycode_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/net/punycode"
)

// Punycode is the label encoding inside "xn--" domain labels (see
// net/idna and net/url for whole domains).
func Example() {
	enc, _ := punycode.Encode("münchen")
	dec, _ := punycode.Decode("mnchen-3ya")
	fmt.Println(enc, dec)
	// Output: mnchen-3ya münchen
}
