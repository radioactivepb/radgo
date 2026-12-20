package regex

import (
	"reflect"
	"testing"
)

// Issue #437: Oniguruma '.' matches anything but '\n' (the package doc,
// and charTest), but its first set was ECMAScript's, without \r, U+2028
// and U+2029, so the prefilter, the alternation guards and automatic
// possessification dropped matches that start or continue with those.
func TestIssue437OnigDotFirstSet(t *testing.T) {
	for _, c := range []struct {
		pat, in string
		want    []int // nil: no match
	}{
		{`.`, "\r", []int{0, 1}},     // prefilter
		{`.`, "\u2028", []int{0, 3}}, //
		{`.`, "\u2029", []int{0, 3}}, //
		{`.x|y`, "\rx", []int{0, 2}}, // alternation guard
		{`.*\r`, "a\r", []int{0, 2}}, // possessive loop
		{`.+\x{2028}$`, "ab\u2028", []int{0, 5}},
		{`a.?\r`, "a\r", []int{0, 2}},
		{`(?:.|\n)x`, "\u2029x", []int{0, 4}},
		// '\n' is still left out, and (?m) (Oniguruma's dot-all) still
		// takes it.
		{`.`, "\n", nil},
		{`.x|y`, "\nx", nil},
		{`.*\n`, "ab\ncd", []int{0, 3}},
		{`a.b`, "a\nb", nil},
		{`(?m)a.b`, "a\nb", []int{0, 3}},
	} {
		re, err := CompileOniguruma(c.pat, OnigOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if got := re.FindStringIndex(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("Oniguruma %q on %q: got %v, want %v", c.pat, c.in, got, c.want)
		}
	}
}

// ECMAScript '.' keeps its four line terminators.
func TestIssue437ECMAScriptDotUnchanged(t *testing.T) {
	for _, c := range []struct {
		pat, flags, in string
		want           []int
	}{
		{`.`, "", "\r", nil},
		{`.`, "u", "\u2028", nil},
		{`.x|y`, "", "\rx", nil},
		{`.*\r`, "", "a\r", []int{0, 2}},
		{`.`, "s", "\r", []int{0, 1}},
	} {
		re := MustCompile(c.pat, c.flags)
		if got := re.FindStringIndex(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("/%s/%s on %q: got %v, want %v", c.pat, c.flags, c.in, got, c.want)
		}
	}
}
