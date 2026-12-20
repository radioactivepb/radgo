package number

import "testing"

// TestUnknownLocaleIssue102: a locale without CLDR data formats as en-US
// and resolves to en-US with no keywords, as Intl.NumberFormat does (Node
// 22.23.5, ICU 78.3); a partial match keeps its language's data and tag.
func TestUnknownLocaleIssue102(t *testing.T) {
	for _, c := range []struct{ tag, want, loc, nu string }{
		{"zz-QQ", "$1,234.50", "en-US", "latn"},
		{"zz", "$1,234.50", "en-US", "latn"},
		{"und", "$1,234.50", "en-US", "latn"},
		{"und-QQ", "$1,234.50", "en-US", "latn"},
		{"zz-u-nu-arab", "$1,234.50", "en-US", "latn"},
		{"fr-QQ", "1 234,50 $US", "fr-QQ", "latn"},
		{"de-QQ-u-nu-arab", "١٬٢٣٤٫٥٠ $", "de-QQ-u-nu-arab", "arab"},
	} {
		f, err := New(c.tag, Options{Style: "currency", Currency: "USD"})
		if err != nil {
			t.Fatal(err)
		}
		if got := f.Format(1234.5); got != c.want {
			t.Errorf("%s: Format = %q, want %q", c.tag, got, c.want)
		}
		r := f.Resolved()
		if r.Locale != c.loc || r.NumberingSystem != c.nu {
			t.Errorf("%s: Resolved locale %q nu %q, want %q %q", c.tag, r.Locale, r.NumberingSystem, c.loc, c.nu)
		}
	}
}
