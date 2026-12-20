package duration

import (
	"errors"
	"math"
	"testing"
)

func fmtOK(t *testing.T, tag string, o Options, d Duration) string {
	t.Helper()
	f, err := New(tag, o)
	if err != nil {
		t.Fatalf("New(%q, %+v): %v", tag, o, err)
	}
	s, err := f.Format(d)
	if err != nil {
		t.Fatalf("Format: %v", err)
	}
	return s
}

func TestExamples(t *testing.T) {
	all := Duration{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	for _, c := range []struct {
		tag  string
		o    Options
		d    Duration
		want string
	}{
		{"en", Options{}, all, "1 yr, 2 mths, 3 wks, 4 days, 5 hr, 6 min, 7 sec, 8 ms, 9 μs, 10 ns"},
		{"en", Options{Style: "narrow"}, all, "1y 2m 3w 4d 5h 6m 7s 8ms 9μs 10ns"},
		{"de", Options{Style: "long"}, Duration{Hours: 1, Minutes: 30}, "1 Stunde, 30 Minuten"},
		{"fr", Options{}, Duration{Hours: 1, Minutes: 30}, "1\u202fh et 30\u00a0min"},
		{"en", Options{Style: "digital"}, Duration{Hours: 1, Minutes: 2, Seconds: 3}, "1:02:03"},
		{"en", Options{Style: "digital", FractionalDigits: Int(3)}, Duration{Hours: 1, Minutes: 2, Seconds: 3, Milliseconds: 456}, "1:02:03.456"},
		{"en", Options{Style: "digital"}, Duration{Seconds: 3}, "0:00:03"},
		{"fi", Options{Style: "digital"}, Duration{Hours: 1, Minutes: 2, Seconds: 3, Milliseconds: 5}, "1.02.03,005"},
		{"ar-EG", Options{Style: "digital"}, Duration{Hours: 1, Minutes: 2, Seconds: 3}, "١:٠٢:٠٣"},
		// The sign goes on the first unit shown only.
		{"en", Options{}, Duration{Hours: -1, Minutes: -30}, "-1 hr, 30 min"},
		{"en", Options{Style: "long"}, Duration{Days: -1}, "-1 day"},
		{"en", Options{}, Duration{}, ""},
		{"en", Options{Years: Unit{Display: "always"}}, Duration{Minutes: 5}, "0 yrs, 5 min"},
		// Fractional units fold into the next larger one, truncated.
		{"en", Options{Style: "long", Milliseconds: Unit{Style: "numeric"}}, Duration{Seconds: 5, Milliseconds: 500}, "5.5 seconds"},
		{"en", Options{Style: "long", Milliseconds: Unit{Style: "numeric"}}, Duration{Milliseconds: 5, Microseconds: 123}, "0.005123 seconds"},
		{"en", Options{Style: "long", Milliseconds: Unit{Style: "numeric"}, FractionalDigits: Int(1)}, Duration{Seconds: 1, Milliseconds: 999}, "1.9 seconds"},
		// Hours padded, minutes and seconds follow digital rules.
		{"en", Options{Hours: Unit{Style: "2-digit"}}, Duration{Hours: 3, Minutes: 4}, "03:04:00"},
		// A zero minutes value with display auto is dropped from numeric output.
		{"en", Options{Hours: Unit{Style: "long", Display: "auto"}, Minutes: Unit{Style: "2-digit", Display: "auto"}}, Duration{Seconds: 71}, "71"},
	} {
		if got := fmtOK(t, c.tag, c.o, c.d); got != c.want {
			t.Errorf("%s %+v %+v = %q, want %q", c.tag, c.o, c.d, got, c.want)
		}
	}
}

func TestOptionErrors(t *testing.T) {
	for _, o := range []Options{
		{Style: "bogus"},
		{Years: Unit{Style: "numeric"}},
		{Hours: Unit{Style: "bogus"}},
		{Hours: Unit{Display: "bogus"}},
		{FractionalDigits: Int(10)},
		{FractionalDigits: Int(-1)},
		{Milliseconds: Unit{Style: "2-digit"}},
		// display "always" on a fractional unit
		{Milliseconds: Unit{Style: "numeric", Display: "always"}},
		{Style: "digital", Nanoseconds: Unit{Display: "always"}},
		// numeric hours force numeric minutes and seconds
		{Hours: Unit{Style: "numeric"}, Minutes: Unit{Style: "long"}},
		{Style: "digital", Seconds: Unit{Style: "short"}},
		// fractional units cannot be followed by a unit with words
		{Style: "digital", Microseconds: Unit{Style: "long"}},
	} {
		if _, err := New("en", o); !errors.Is(err, ErrOption) {
			t.Errorf("New(%+v) = %v, want ErrOption", o, err)
		}
	}
	if _, err := New("not a tag", Options{}); err == nil {
		t.Error("bad tag accepted")
	}
}

func TestDurationErrors(t *testing.T) {
	f, _ := New("en", Options{})
	for _, d := range []Duration{
		{Hours: 1, Minutes: -1},
		{Hours: 1.5},
		{Seconds: math.NaN()},
		{Days: math.Inf(1)},
		{Years: 1 << 32},
		{Seconds: 1 << 53},
		{Milliseconds: 1e19},
	} {
		if _, err := f.Format(d); !errors.Is(err, ErrDuration) {
			t.Errorf("Format(%+v) = %v, want ErrDuration", d, err)
		}
	}
	if s, err := f.Format(Duration{Milliseconds: 9e15}); err != nil || s == "" {
		t.Errorf("large valid duration: %q %v", s, err)
	}
}

func TestParts(t *testing.T) {
	f, _ := New("en", Options{Style: "digital"})
	ps, _ := f.FormatToParts(Duration{Hours: -1, Minutes: -2, Seconds: -3, Milliseconds: -500})
	want := []Part{
		{"minusSign", "-", "hour"}, {"integer", "1", "hour"}, {"literal", ":", ""},
		{"integer", "02", "minute"}, {"literal", ":", ""},
		{"integer", "03", "second"}, {"decimal", ".", "second"}, {"fraction", "5", "second"},
	}
	if len(ps) != len(want) {
		t.Fatalf("parts = %v", ps)
	}
	for i := range ps {
		if ps[i] != want[i] {
			t.Errorf("part %d = %v, want %v", i, ps[i], want[i])
		}
	}
}

func TestResolved(t *testing.T) {
	f, err := New("en-u-nu-arab", Options{Style: "digital"})
	if err != nil {
		t.Fatal(err)
	}
	r := f.Resolved()
	if r.Locale != "en-u-nu-arab" || r.NumberingSystem != "arab" || r.Hours != (Unit{"numeric", "always"}) ||
		r.Minutes != (Unit{"2-digit", "always"}) || r.Milliseconds != (Unit{"numeric", "auto"}) || r.FractionalDigits != -1 {
		t.Errorf("%+v", r)
	}
}

func FuzzFormat(f *testing.F) {
	f.Add("en", uint8(3), uint32(0x12345), int64(90061), int64(500), int64(7))
	f.Add("ar-EG", uint8(7), uint32(0xffff), int64(-3), int64(1), int64(2))
	units := []string{"", "long", "short", "narrow", "numeric", "2-digit"}
	disp := []string{"", "auto", "always"}
	f.Fuzz(func(t *testing.T, tag string, style uint8, bits uint32, a, b, c int64) {
		o := Options{Style: []string{"", "long", "short", "narrow", "digital"}[int(style)%5]}
		us := []*Unit{&o.Years, &o.Months, &o.Weeks, &o.Days, &o.Hours, &o.Minutes, &o.Seconds, &o.Milliseconds, &o.Microseconds, &o.Nanoseconds}
		for i, u := range us {
			u.Style = units[int(bits>>(3*i))%len(units)]
			u.Display = disp[int(bits>>(3*i+1)>>(i%2))%len(disp)]
		}
		if bits&1 != 0 {
			o.FractionalDigits = Int(int(bits>>8) % 10)
		}
		df, err := New(tag, o)
		if err != nil {
			return
		}
		sign := int64(1)
		if a < 0 {
			sign = -1
		}
		abs := func(x int64) float64 { return float64(sign * (x%1000000007 + 1000000007) % 1000000007) }
		d := Duration{Hours: abs(a), Minutes: abs(b), Seconds: abs(c), Milliseconds: abs(a + b), Microseconds: abs(b + c), Nanoseconds: abs(a ^ c)}
		if bits&2 != 0 {
			d.Days, d.Weeks = abs(c), abs(a)
		}
		if _, err := df.FormatToParts(d); err != nil && !errors.Is(err, ErrDuration) {
			t.Fatal(err)
		}
	})
}
