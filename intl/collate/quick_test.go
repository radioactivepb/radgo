package collate

import "testing"

// zh and ja fail to build ("primary tailoring gap too small" after
// &[last regular] <* with thousands of ideographs); see PLAN.md.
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
