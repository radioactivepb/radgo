package idna

import "testing"

// TestLeadingDelimiterLabel: "xn---tda" is not valid Punycode (see
// net/punycode's TestDecodeLeadingDelimiter), so UTS #46 processing
// must report an error. radlib decodes it as "ü" and ToASCII rewrites it
// to "xn--tda": two different ASCII host names become one.
func TestLeadingDelimiterLabel(t *testing.T) {
	for _, p := range []*Profile{Lookup, WHATWG} {
		if a, err := p.ToASCII("xn---tda.example"); err == nil {
			t.Errorf("ToASCII(xn---tda.example) = %q, want an error", a)
		}
		if u, err := p.ToUnicode("xn---tda.example"); err == nil {
			t.Errorf("ToUnicode(xn---tda.example) = %q, want an error", u)
		}
	}
}
