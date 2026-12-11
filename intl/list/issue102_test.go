package list

import "testing"

// TestUnknownLocaleIssue102: a locale without CLDR data formats as en-US
// and reports en-US, as Intl.ListFormat does (Node 22.23.5, ICU 78.3);
// a partial match keeps its language's data and its own tag.
func TestUnknownLocaleIssue102(t *testing.T) {
	for _, c := range []struct{ tag, want, loc string }{
		{"zz-QQ", "a, b, and c", "en-US"},
		{"zz", "a, b, and c", "en-US"},
		{"und", "a, b, and c", "en-US"},
		{"und-FR", "a, b, and c", "en-US"},
		{"zz-Arab", "a, b, and c", "en-US"},
		{"xx-Latn-FR", "a, b, and c", "en-US"},
		{"zz-u-nu-arab", "a, b, and c", "en-US"},
		{"fr-QQ", "a, b et c", "fr-QQ"},
		{"en-QQ", "a, b, and c", "en-QQ"},
	} {
		f, err := New(c.tag, Options{})
		if err != nil {
			t.Fatal(err)
		}
		if got := f.Format([]string{"a", "b", "c"}); got != c.want {
			t.Errorf("%s: Format = %q, want %q", c.tag, got, c.want)
		}
		if got := f.Locale(); got != c.loc {
			t.Errorf("%s: Locale = %q, want %q", c.tag, got, c.loc)
		}
	}
}
