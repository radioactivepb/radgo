package number

import "testing"

// TestServiceFallbackIssue107: a locale is available to NumberFormat only
// when ICU has NumberElements for it, as V8 decides (Node 22.23.5, ICU
// 78.3): lag, lkt, mgo and za give en-US, and so do CLDR locales ICU does
// not ship (jbo, la, co, ht). ii's and csw's ICU data equals root's and
// they stay available.
func TestServiceFallbackIssue107(t *testing.T) {
	for _, c := range []struct{ tag, want, loc string }{
		{"lag", "$1,234.50", "en-US"},
		{"lkt", "$1,234.50", "en-US"},
		{"mgo-CM", "$1,234.50", "en-US"},
		{"za", "$1,234.50", "en-US"},
		{"jbo", "$1,234.50", "en-US"},
		{"art-lojban", "$1,234.50", "en-US"},
		{"la", "$1,234.50", "en-US"},
		{"co", "$1,234.50", "en-US"},
		{"ht", "$1,234.50", "en-US"},
		{"bgn", "$1,234.50", "en-US"},
		{"ii", "US$\u00a01,234.50", "ii"},
		{"csw", "US$\u00a01,234.50", "csw"},
		{"agq", "1\u00a0234,50\u00a0US$", "agq"},
		{"az-Arab", "1.234,50\u00a0US$", "az-Arab"},
	} {
		f, err := New(c.tag, Options{Style: "currency", Currency: "USD"})
		if err != nil {
			t.Fatal(err)
		}
		if got := f.Format(1234.5); got != c.want {
			t.Errorf("%s: Format = %q, want %q", c.tag, got, c.want)
		}
		if got := f.Resolved().Locale; got != c.loc {
			t.Errorf("%s: Resolved locale %q, want %q", c.tag, got, c.loc)
		}
	}
}
