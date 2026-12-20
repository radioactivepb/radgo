package reltime

import "testing"

// TestUnknownLocaleIssue102: a locale without CLDR data formats as en-US,
// as Intl.RelativeTimeFormat does (Node 22.23.5, ICU 78.3), numbering
// system keywords included; a partial match keeps its language's data.
func TestUnknownLocaleIssue102(t *testing.T) {
	for _, c := range []struct {
		tag  string
		v    float64
		u    string
		opt  Options
		want string
	}{
		{"zz-QQ", 0, "day", Options{}, "in 0 days"},
		{"zz-QQ", -3, "day", Options{}, "3 days ago"},
		{"zz-QQ", -1, "day", Options{Numeric: "auto"}, "yesterday"},
		{"und", -3, "day", Options{}, "3 days ago"},
		{"zz-u-nu-arab", -3, "day", Options{}, "3 days ago"},
		{"fr-QQ", -3, "day", Options{}, "il y a 3 jours"},
		{"de-QQ-u-nu-arab", -3, "day", Options{}, "vor ٣ Tagen"},
	} {
		f, err := New(c.tag, c.opt)
		if err != nil {
			t.Fatal(err)
		}
		got, err := f.Format(c.v, c.u)
		if err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("%s %v %s: %q, want %q", c.tag, c.v, c.u, got, c.want)
		}
	}
}
