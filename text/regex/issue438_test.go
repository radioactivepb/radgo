package regex

import (
	"reflect"
	"testing"
)

// Issue #438: Oniguruma \b and \B tested the UTF-16 code unit on each
// side, so a supplementary word character (U+1D400 is \w in Oniguruma)
// counted as a non-word character.
func TestIssue438OnigWordBoundarySupplementary(t *testing.T) {
	const A = "\U0001D400" // MATHEMATICAL BOLD CAPITAL A, 4 bytes
	for _, c := range []struct {
		pat, in string
		want    []int // nil: no match
	}{
		{`\w\b`, A, []int{0, 4}},
		{`\ba`, A + "a", nil},
		{`\B`, A, nil},
		{`\b`, A, []int{0, 0}},
		{`\Ba`, A + "a", []int{4, 5}},
		{`\b\w+\b`, "- " + A + "b" + A + " y", []int{2, 11}},
		{`.\b`, A + A + " ", []int{4, 8}},
		{`\B.`, A + "\U00020000!", []int{4, 8}}, // CJK Extension B is \w too
		// A supplementary character that is not \w (U+1F600) is a boundary.
		{`a\b`, "a\U0001F600", []int{0, 1}},
		{`\B`, "\U0001F600", []int{0, 0}},
		// BMP text is unchanged.
		{`\bé\b`, "(é)", []int{1, 3}},
		{`\Bb`, "ab", []int{1, 2}},
		{`\b`, "", nil},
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

// ECMAScript \b is ASCII (with the u and i flags, plus U+017F and
// U+212A) and still reads one unit.
func TestIssue438ECMAScriptWordBoundaryUnchanged(t *testing.T) {
	for _, c := range []struct {
		pat, flags, in string
		want           []int
	}{
		{`\ba`, "u", "\U0001D400a", []int{4, 5}},
		{`\B`, "u", "\U0001D400", []int{0, 0}},
		{`\b`, "ui", "\u017F", []int{0, 0}},
	} {
		re := MustCompile(c.pat, c.flags)
		if got := re.FindStringIndex(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("/%s/%s on %q: got %v, want %v", c.pat, c.flags, c.in, got, c.want)
		}
	}
}
