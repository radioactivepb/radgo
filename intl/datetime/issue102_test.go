package datetime

import (
	"testing"
	"time"
)

// TestUnknownLocaleIssue102: a locale without CLDR data formats as en-US
// and resolves to en-US with no keywords, as Intl.DateTimeFormat does
// (Node 22.23.5, ICU 78.3); a partial match keeps its language's data.
// Node's format() prints a plain space before "PM" where ICU, its
// formatToParts and this package give U+202F (see testdata).
func TestUnknownLocaleIssue102(t *testing.T) {
	d := time.Date(2024, 3, 5, 15, 4, 0, 0, time.UTC)
	for _, c := range []struct {
		tag  string
		o    Options
		want string
		loc  string
		hc   string
	}{
		{"zz-QQ", Options{DateStyle: "long"}, "March 5, 2024", "en-US", ""},
		{"zz-QQ", Options{DateStyle: "long", TimeStyle: "short"}, "March 5, 2024 at 3:04\u202fPM", "en-US", "h12"},
		{"und", Options{DateStyle: "long", TimeStyle: "short"}, "March 5, 2024 at 3:04\u202fPM", "en-US", "h12"},
		{"und-FR", Options{DateStyle: "long", TimeStyle: "short"}, "March 5, 2024 at 3:04\u202fPM", "en-US", "h12"},
		{"zz-QQ-u-hc-h23", Options{DateStyle: "long", TimeStyle: "short"}, "March 5, 2024 at 3:04\u202fPM", "en-US", "h12"},
		{"zz-u-nu-arab", Options{DateStyle: "long"}, "March 5, 2024", "en-US", ""},
		{"zz-Cyrl-RU", Options{}, "3/5/2024", "en-US", ""},
		{"fr-QQ", Options{DateStyle: "long", TimeStyle: "short"}, "5 mars 2024 à 15:04", "fr-QQ", "h23"},
	} {
		c.o.TimeZone = "UTC"
		f, err := New(c.tag, c.o)
		if err != nil {
			t.Fatal(err)
		}
		if got := f.Format(d); got != c.want {
			t.Errorf("%s %+v: Format = %q, want %q", c.tag, c.o, got, c.want)
		}
		r := f.Resolved()
		if r.Locale != c.loc || r.HourCycle != c.hc {
			t.Errorf("%s: Resolved locale %q hc %q, want %q %q", c.tag, r.Locale, r.HourCycle, c.loc, c.hc)
		}
	}
}
