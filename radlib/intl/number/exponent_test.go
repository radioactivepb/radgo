package number

import "testing"

// TestHugeExponents: decimal strings with exponents far past the float64
// range format as infinity, a zero mantissa as zero whatever its exponent,
// and values too close to zero as their fraction-digit rounding gives
// (Intl.NumberFormat does the same). Before, exponents past ±1e8 were an
// error.
func TestHugeExponents(t *testing.T) {
	f, err := New("en", Options{})
	if err != nil {
		t.Fatal(err)
	}
	ceil, err := New("en", Options{MaximumFractionDigits: Int(2), RoundingMode: "ceil"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		f        *Formatter
		in, want string
	}{
		{f, "1e400", "∞"},
		{f, "1e10000000", "∞"},
		{f, "1e2000000000", "∞"},
		{f, "-1e2000000000", "-∞"},
		// Each digit past 1e8 used to overflow a 32-bit int (GOARCH=386).
		{f, "1e3000000000", "∞"},
		{f, "1e4000000000", "∞"},
		{f, "1e-3000000000", "0"},
		{f, "1e+9223372036854775808", "∞"},
		{f, "0.0001e400", "∞"},
		{f, "0e999999999", "0"},
		{f, "0e-99999999999999999999", "0"},
		{f, "-0e5", "-0"},
		{f, "1e-400", "0"},
		{f, "1e-1000000", "0"},
		{f, "-1e-2000000000", "-0"},
		{f, "1e-9223372036854775809", "0"},
		{ceil, "1e-1000000", "0.01"},
		{ceil, "1e-5", "0.01"},
	} {
		got, err := c.f.FormatString(c.in)
		if err != nil || got != c.want {
			t.Errorf("FormatString(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	// With significant digits the exact output of a tiny value would be
	// as long as its exponent: that stays an error.
	sig, err := New("en", Options{MaximumSignificantDigits: Int(3)})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := sig.FormatString("1e-1000000"); err == nil {
		t.Errorf("significant digits: FormatString(1e-1000000) = %.40q, want an error", got)
	}
	for _, in := range []string{"1e", "1e+", "1e-", "1e1.5", "1ee5", "1e 5"} {
		if got, err := f.FormatString(in); err == nil {
			t.Errorf("FormatString(%q) = %q, want an error", in, got)
		}
	}
}
