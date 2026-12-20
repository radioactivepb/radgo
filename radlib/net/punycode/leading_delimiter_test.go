package punycode

import "testing"

// TestDecodeLeadingDelimiter: RFC 3492 section 6.2 skips the last
// delimiter only "if more than zero code points were consumed" before
// it. In "-tda" nothing comes before the delimiter, so decoding starts
// at "-", which is not a digit, and must fail (ICU, golang.org/x/net/idna
// and the RFC's own sample code all fail). Accepting it gives two
// spellings of every label that has no ASCII characters.
func TestDecodeLeadingDelimiter(t *testing.T) {
	if s, err := Decode("tda"); err != nil || s != "ü" {
		t.Fatalf("Decode(tda) = %q, %v", s, err)
	}
	for _, in := range []string{"-tda", "-4ca", "-"} {
		if s, err := Decode(in); err == nil {
			t.Errorf("Decode(%q) = %q, want an error", in, s)
		}
	}
}
