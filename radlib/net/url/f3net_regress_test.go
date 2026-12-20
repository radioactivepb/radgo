package url

import "testing"

// #369 asked for ASCII hosts with invalid "xn--" labels to be rejected, as
// browsers and Node do. The URL Standard (whatwg/url main, "domain to
// ASCII") says the opposite: when beStrict is false and the domain is
// ASCII, the result is the domain lowercased "regardless of Unicode
// ToASCII's outcome, due to web compatibility", and the current WPT
// urltestdata.json and toascii.json (refreshed in testdata) expect these
// inputs to parse. This pins the standard's behaviour.
func TestASCIIPunycodeHostPerStandard(t *testing.T) {
	for in, want := range map[string]string{
		"https://xn--/":              "https://xn--/",
		"https://xn--a/":             "https://xn--a/",
		"http://a.b.c.XN--pokxncvks": "http://a.b.c.xn--pokxncvks/",
		"https://xn--tda}/":          "https://xn--tda}/",
	} {
		u, err := Parse(in)
		if err != nil || u.String() != want {
			t.Errorf("Parse(%q) = %v, %v; want %q", in, u, err, want)
		}
	}
	// A non-ASCII domain runs ToASCII on every label, so the same label fails.
	if _, err := Parse("https://xn--a.é/"); err == nil {
		t.Error("xn--a.é accepted")
	}
	// beStrict runs ToASCII on ASCII input too.
	if _, err := DomainToASCII("xn--a", true); err == nil {
		t.Error(`DomainToASCII("xn--a", true) accepted`)
	}
}
