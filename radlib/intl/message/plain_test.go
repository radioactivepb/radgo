package message

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/internal/intlplain"
	"git.radon.win/radon/radgo/radlib/intl/datetime"
	"git.radon.win/radon/radgo/radlib/intl/number"
)

// TestPlain: the formatters of internal/intlplain give what the full ones
// do, and an error, not a wrong text, for what needs the tables they lack.
func TestPlain(t *testing.T) {
	now := time.Date(2027, 1, 2, 15, 4, 5, 0, time.UTC)
	for _, tag := range []string{"en", "de-AT", "ar-EG", "fa", "ja", "zz", "hi-u-nu-deva"} {
		full, err := New(tag, Options{})
		if err != nil {
			t.Fatal(err)
		}
		p, err := intlplain.Message(tag, Options{})
		if err != nil {
			t.Fatal(err)
		}
		msg := p.(*Formatter)
		args := Args{"n": 1234.5, "s": 0.25, "w": "x", "t": now}
		for _, pat := range []string{"{n, number} {s, number, percent} {w}", "{n, plural, one {# cat} other {# cats}}", "{n, number, integer}"} {
			want, err1 := full.Format(pat, args)
			if got, err2 := msg.Format(pat, args); got != want || err1 != nil || err2 != nil {
				t.Errorf("%s: %q gives %q, %v; want %q, %v", tag, pat, got, err2, want, err1)
			}
		}
		for _, pat := range []string{"{t, date}", "{t, time, short}", "{n, number, ::currency/EUR}", "{n, number, ::unit/meter}"} {
			if _, err := full.Format(pat, args); err != nil {
				t.Errorf("%s: %q: %v", tag, pat, err)
			}
			if got, err := msg.Format(pat, args); err == nil {
				t.Errorf("%s: %q gives %q without its tables", tag, pat, got)
			}
		}

		for _, o := range []datetime.Options{{DateStyle: "full"}, {DateStyle: "medium", TimeStyle: "medium", TimeZone: "UTC"}, {Year: "numeric", Month: "long"}} {
			a, err1 := datetime.New(tag, o)
			b, err2 := intlplain.Date(tag, o)
			if err1 != nil || err2 != nil {
				t.Fatal(err1, err2)
			}
			if want, got := a.Format(now), b.(*datetime.Formatter).Format(now); got != want {
				t.Errorf("%s: date %q, want %q", tag, got, want)
			}
		}
	}
	for _, o := range []datetime.Options{{TimeStyle: "full"}, {TimeStyle: "long"}, {TimeZoneName: "short"}} {
		if _, err := intlplain.Date("en", o); err == nil {
			t.Errorf("a date with a zone's name needs no names: %+v", o)
		}
	}
	for _, o := range []number.Options{{Style: "currency", Currency: "EUR"}, {Style: "unit", Unit: "meter"}} {
		if _, err := intlplain.Number("en", o); err == nil {
			t.Errorf("no error for %+v", o)
		}
	}
}
