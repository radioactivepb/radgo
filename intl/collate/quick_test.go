package collate

import "testing"

func TestQuickLocales(t *testing.T) {
	cases := []struct {
		loc  string
		o    Options
		a, b string
		want int
	}{
		{"en", Options{}, "a", "B", -1},
		{"en", Options{}, "a", "A", -1},
		{"de", Options{Collation: "phonebk"}, "Äb", "Af", -1},
		{"sv", Options{}, "z", "ä", -1},
		{"da", Options{}, "A", "a", -1},
		{"es", Options{}, "n", "ñ", -1},
		{"es", Options{}, "ñ", "o", -1},
		{"en", Options{Numeric: Bool(true)}, "a2", "a10", -1},
		{"en", Options{Sensitivity: "base"}, "a", "Á", 0},
		{"cs", Options{}, "h", "ch", -1},
		{"cs", Options{}, "ch", "i", -1},
		{"zh", Options{}, "阿", "爸", -1},
		{"zh", Options{Collation: "stroke"}, "一", "二", -1},
		{"ja", Options{}, "あ", "ア", 0}, // kana differ only at the quaternary level, as in V8
		{"ja", Options{}, "ア", "い", -1},
		{"ja", Options{Sensitivity: "base"}, "あ", "ア", 0},
	}
	for _, c := range cases {
		col, err := New([]string{c.loc}, c.o)
		if err != nil {
			t.Fatalf("%s: %v", c.loc, err)
		}
		if got := col.Compare(c.a, c.b); got != c.want {
			t.Errorf("%s %+v: Compare(%q, %q) = %d, want %d", c.loc, c.o, c.a, c.b, got, c.want)
		}
	}
}

// A collator with no available requested locale uses DefaultLocale.
func TestDefaultLocale(t *testing.T) {
	const _ string = DefaultLocale // a constant
	for _, tags := range [][]string{nil, {"zz"}, {"qaa-Latn"}} {
		c, err := New(tags, Options{})
		if err != nil {
			t.Fatalf("New(%q): %v", tags, err)
		}
		if got := c.Resolved().Locale; got != DefaultLocale {
			t.Errorf("New(%q) resolved %q, want DefaultLocale %q", tags, got, DefaultLocale)
		}
	}
}
