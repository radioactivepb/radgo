package regex

import "testing"

// A loop body's follow set includes what follows the loop, not only
// another iteration (#263). Expected values are ECMAScript's and Go's.
func TestPossessInsideCountedLoop(t *testing.T) {
	for _, c := range []struct {
		pat, in string
		want    []int
	}{
		{"(?:[^a]a?){2}a", "cda", []int{0, 3}},                  // got no match
		{"(?:[^a]a?){2}[ab]", "dacdac", []int{2, 5}},            // got no match
		{"^(.|\\w(?:c[ab]{1,2})?.)[ab]?$", "ccba", []int{0, 4}}, // got no match
	} {
		m := MustCompile(c.pat, "").FindStringIndex(c.in)
		if len(m) != 2 || m[0] != c.want[0] || m[1] != c.want[1] {
			t.Errorf("%q on %q: got %v, want %v", c.pat, c.in, m, c.want)
		}
	}
}
