package message

import "testing"

// TestUnknownLocaleIssue104: plural and selectordinal pick categories by
// en rules for a locale with no CLDR plural rules, as the number they
// format does after #102 (Intl.PluralRules gives en-US for zz and agq).
func TestUnknownLocaleIssue104(t *testing.T) {
	const pat = "{n, plural, one {# file} other {# files}}, {n, selectordinal, one {#st} two {#nd} few {#rd} other {#th}}"
	for _, c := range []struct {
		tag  string
		n    int
		want string
	}{
		{"zz", 1, "1 file, 1st"},
		{"zz", 2, "2 files, 2nd"},
		{"zz-QQ", 1, "1 file, 1st"},
		{"und", 1, "1 file, 1st"},
		{"jbo", 1, "1 files, 1th"},
		{"en", 3, "3 files, 3rd"},
	} {
		f, err := New(c.tag, Options{})
		if err != nil {
			t.Fatal(err)
		}
		got, err := f.Format(pat, Args{"n": c.n})
		if err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("%s n=%d: %q, want %q", c.tag, c.n, got, c.want)
		}
	}
}
