package reltime

import "testing"

// TestServiceFallbackIssue107: RelativeTimeFormat takes every locale ICU
// ships, as V8 does (Node 22.23.5, ICU 78.3): agq and lag keep their (root)
// patterns, while CLDR locales ICU does not ship (jbo, la, gn) give en-US.
func TestServiceFallbackIssue107(t *testing.T) {
	for _, c := range []struct{ tag, want string }{
		{"jbo", "3 days ago"},
		{"art-lojban", "3 days ago"},
		{"la", "3 days ago"},
		{"gn", "3 days ago"},
		{"agq", "-3 d"},
		{"lag", "-3 d"},
		{"az-Arab", "3 gün öncə"},
	} {
		f, err := New(c.tag, Options{})
		if err != nil {
			t.Fatal(err)
		}
		got, err := f.Format(-3, "day")
		if err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("%s: Format = %q, want %q", c.tag, got, c.want)
		}
	}
}

// TestPluralRulesIssue107: plural forms are picked by the locale's CLDR
// rules, or root's ("other" only) for a locale without any, as ICU's
// RelativeTimeFormat does; not by the en rules intl/plural gives such a
// locale since #104 (Node 22.23.5: yrl "1 ara itá resê", "aikué 1 hura
// itá").
func TestPluralRulesIssue107(t *testing.T) {
	f, err := New("yrl", Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		v    float64
		u    string
		want string
	}{
		{1, "day", "1 ara itá resê"},
		{-1, "hour", "aikué 1 hura itá"},
	} {
		got, err := f.Format(c.v, c.u)
		if err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("yrl %v %s = %q, want %q", c.v, c.u, got, c.want)
		}
	}
}

// TestNumberingKeywordIssue107: the tag's -u-nu- keyword is kept for an
// ICU locale without number data (lag, lkt, mgo, za), which
// RelativeTimeFormat takes though NumberFormat does not (Node 22.23.5,
// review comment 2398).
func TestNumberingKeywordIssue107(t *testing.T) {
	for _, c := range []struct{ tag, want string }{
		{"lag-u-nu-arab", "-٣ d"},
		{"lkt-u-nu-arab", "Hékta ٣-čháŋ k’uŋ héhaŋ"},
		{"mgo-u-nu-arab", "-٣ d"},
		{"za-CN-u-nu-hanidec", "-三 d"},
		{"agq-u-nu-arab", "-٣ d"},
		{"bo-u-nu-tibt", "-༣ d"},
	} {
		f, err := New(c.tag, Options{})
		if err != nil {
			t.Fatal(err)
		}
		got, err := f.Format(-3, "day")
		if err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("%s: Format = %q, want %q", c.tag, got, c.want)
		}
	}
}
