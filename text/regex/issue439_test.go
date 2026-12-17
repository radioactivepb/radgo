package regex

import (
	"reflect"
	"testing"
)

// Issue #439: in u/v mode a back reference compared code units, so a lone
// high surrogate captured by (.) matched the first half of a following
// pair. The input is code points there: V8 (node 22) finds no match for
// /(.)\1/u on D801 D801 DC28. The results below are node 22's.
func TestIssue439BackrefSplitsPair(t *testing.T) {
	for _, c := range []struct {
		pat, flags string
		in         []uint16
		want       []int // nil: no match
	}{
		{`(.)\1`, "u", []uint16{0xD801, 0xD801, 0xDC28}, nil},
		{`(.)\1`, "ui", []uint16{0xD801, 0xD801, 0xDC28}, nil},
		{`(.)\1`, "v", []uint16{0xD801, 0xD801, 0xDC28}, nil},
		// Without u the input is code units, as before.
		{`(.)\1`, "", []uint16{0xD801, 0xD801, 0xDC28}, []int{0, 2, 0, 1}},
		// Two lone surrogates still match, and so does one before a BMP unit.
		{`(.)\1`, "u", []uint16{0xD801, 0xD801, 0xD801}, []int{0, 2, 0, 1}},
		{`(.)\1x`, "u", []uint16{0xD801, 0xD801, 'x'}, []int{0, 3, 0, 1}},
		// Read backwards in a lookbehind: no start inside a pair.
		{`(?<=\1(.))x`, "u", []uint16{0xD801, 0xDC28, 0xDC28, 'x'}, nil},
		{`(?<=(.)\1)x`, "u", []uint16{0xDC28, 0xD801, 0xDC28, 'x'}, []int{3, 4, 1, 3}},
		{`(\udc28)\1`, "u", []uint16{0xDC28, 0xD801, 0xDC28}, nil},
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
			t.Errorf("/%s/%s on %x: got %v, want %v", c.pat, c.flags, c.in, got, c.want)
		}
	}
}
