package duration

import "testing"

// TestUnknownLocaleIssue102: a locale without CLDR data formats as en-US
// and reports en-US, as the other intl packages and Intl do; a partial
// match keeps its language's data.
func TestUnknownLocaleIssue102(t *testing.T) {
	d := Duration{Hours: 1, Minutes: 2, Seconds: 3, Milliseconds: 500}
	for _, c := range []struct{ tag, style, want, loc string }{
		{"zz-QQ", "digital", "1:02:03.5", "en-US"},
		{"zz-QQ", "long", "1 hour, 2 minutes, 3 seconds, 500 milliseconds", "en-US"},
		{"zz-u-nu-arab", "digital", "1:02:03.5", "en-US"},
		{"und", "short", "1 hr, 2 min, 3 sec, 500 ms", "en-US"},
		{"fr-QQ", "digital", "1:02:03,5", "fr-QQ"},
	} {
		f, err := New(c.tag, Options{Style: c.style})
		if err != nil {
			t.Fatal(err)
		}
		got, err := f.Format(d)
		if err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("%s %s: Format = %q, want %q", c.tag, c.style, got, c.want)
		}
		if l := f.Locale(); l != c.loc {
			t.Errorf("%s: Locale = %q, want %q", c.tag, l, c.loc)
		}
	}
}
