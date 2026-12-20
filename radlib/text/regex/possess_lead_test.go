package regex

import "testing"

// Expected values are what ECMAScript, Oniguruma and Go's regexp give.
// leadLoop's skip is only sound for an unbounded loop: a bounded one
// started later can end elsewhere (#262).
func TestLeadLoopBoundedLeftmost(t *testing.T) {
	for _, c := range []struct {
		pat, in string
		want    []int
	}{
		{"a{1,2}b", "aaab", []int{1, 4}},     // got [2 4]
		{"a{2,3}b", "aaaab", []int{1, 5}},    // got no match
		{"bb{1,2}c", "cbbbbc", []int{2, 6}},  // got no match
		{"[ab][ab]?c", "abacb", []int{1, 4}}, // got [2 4]
	} {
		m := MustCompile(c.pat, "").FindStringIndex(c.in)
		if len(m) != 2 || m[0] != c.want[0] || m[1] != c.want[1] {
			t.Errorf("%q on %q: got %v, want %v", c.pat, c.in, m, c.want)
		}
	}
}
