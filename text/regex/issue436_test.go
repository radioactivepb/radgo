package regex

import (
	"reflect"
	"testing"
)

// Issue #436: a case-insensitive back reference in u/v mode compared
// UTF-16 code units, so a supplementary letter never matched its other
// case. V8 (node 22): /(\u{10400})\\1/ui.exec("\u{10400}\u{10428}")
// matches at [0,4].
func TestIssue436BackrefFoldSupplementary(t *testing.T) {
	deseret := []uint16{0xD801, 0xDC00, 0xD801, 0xDC28} // U+10400 U+10428
	for _, c := range []struct {
		pat, flags string
		in         []uint16
		want       []int // nil: no match
	}{
		{`(\u{10400})\1`, "ui", deseret, []int{0, 4, 0, 2}},
		{`(\u{10400})\1`, "vi", deseret, []int{0, 4, 0, 2}},
		{`(?<=(\u{10400}))\1`, "ui", deseret, []int{2, 4, 0, 2}},
		{`(?<a>\u{10428})\k<a>`, "ui", []uint16{0xD801, 0xDC28, 0xD801, 0xDC00}, []int{0, 4, 0, 2}},
		// Lookbehind: the reference before the group reads backwards.
		{`(?<=\1(\u{10400}))x`, "ui", []uint16{0xD801, 0xDC28, 0xD801, 0xDC00, 'x'}, []int{4, 5, 2, 4}},
		// Adlam (U+1E900 / U+1E922) and a mixed BMP and supplementary run.
		{`(\u{1E900}a\u{10400})-\1`, "ui", []uint16{0xD83A, 0xDD00, 'a', 0xD801, 0xDC00, '-', 0xD83A, 0xDD22, 'A', 0xD801, 0xDC28}, []int{0, 11, 0, 5}},
		// Not a case pair: no match (U+10400 and U+10429).
		{`(\u{10400})\1`, "ui", []uint16{0xD801, 0xDC00, 0xD801, 0xDC29}, nil},
		// Without i the reference is exact.
		{`(\u{10400})\1`, "u", deseret, nil},
		{`(\u{10400})\1`, "u", []uint16{0xD801, 0xDC00, 0xD801, 0xDC00}, []int{0, 4, 0, 2}},
		// Without u the units are compared as before: no fold of a pair.
		{`(\ud801\udc00)\1`, "i", deseret, nil},
		// BMP folding is unchanged, with the long s and the Kelvin sign.
		{`(k\u017F)\1`, "ui", []uint16{'k', 0x017F, 0x212A, 'S'}, []int{0, 4, 0, 2}},
		{`(ab)\1`, "i", []uint16{'a', 'b', 'A', 'B'}, []int{0, 4, 0, 2}},
		// A lone surrogate in the capture is still compared as a unit.
		{`(\ud801)\1`, "ui", []uint16{0xD801, 0xD801}, []int{0, 2, 0, 1}},
	} {
		re := MustCompile(c.pat, c.flags)
		m, err := re.ExecUTF16(c.in, 0)
		if err != nil {
			t.Errorf("/%s/%s: %v", c.pat, c.flags, err)
			continue
		}
		var got []int
		if m != nil {
			got = m.Groups
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("/%s/%s on %04X: got %v, want %v", c.pat, c.flags, c.in, got, c.want)
		}
	}
}
