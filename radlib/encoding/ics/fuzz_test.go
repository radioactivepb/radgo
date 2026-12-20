package ics

import (
	"errors"
	"os"
	"testing"
)

func FuzzParse(f *testing.F) {
	for _, name := range []string{"rfc5545-3.6.1.ics", "planner.ics"} {
		b, err := os.ReadFile("testdata/" + name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Add([]byte("BEGIN:VCALENDAR\nX;P=\"a:b\";Q=^^^n,r:v\n \xe2\n \x82\xac\nBEGIN:VEVENT\nEND:VEVENT\nEND:VCALENDAR"))
	f.Add([]byte("BEGIN:A\nBEGIN:B\nEND:A\n"))
	opt := &Options{MaxLineLength: 4096, MaxSize: 1 << 16, MaxProperties: 200, MaxParams: 400, MaxComponents: 50, MaxDepth: 6, MaxCalendars: 20}
	f.Fuzz(func(t *testing.T, b []byte) {
		cals, err := Parse(b, opt)
		if err != nil {
			var se *SyntaxError
			if !errors.Is(err, ErrTooLarge) && !errors.As(err, &se) {
				t.Fatalf("unexpected error type %T: %v", err, err)
			}
			return
		}
		for _, c := range cals {
			var walk func(*Component)
			walk = func(c *Component) {
				for _, p := range c.Properties {
					p.Text()
					p.Values()
					p.Time(nil)
					p.Times(nil)
					p.Duration()
				}
				for _, s := range c.Components {
					walk(s)
				}
			}
			walk(c)
			out, err := c.Bytes()
			if err != nil {
				continue // control characters in values cannot be written
			}
			again, err := Parse(out, nil)
			if err != nil || len(again) != 1 {
				t.Fatalf("reparse of written component: %v\n%q\nfrom %q", err, out, b)
			}
			out2, err := again[0].Bytes()
			if err != nil || string(out2) != string(out) {
				t.Fatalf("write not stable:\n%q\n%q", out, out2)
			}
		}
	})
}

func FuzzDuration(f *testing.F) {
	for _, s := range []string{"PT15M", "-P1W", "P1DT2H3M4S", "P", "PT"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		d, err := ParseDuration(s)
		if err != nil {
			return
		}
		d2, err := ParseDuration(FormatDuration(d))
		if err != nil || d2 != d {
			t.Fatalf("%q: %v -> %q -> %v, %v", s, d, FormatDuration(d), d2, err)
		}
	})
}
