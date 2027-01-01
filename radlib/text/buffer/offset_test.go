package buffer

import (
	"math"
	"testing"
)

func TestOffsetExtremeColumns(t *testing.T) {
	s := NewString("a\n界\r\n\nz").Snapshot()
	for _, tc := range []struct{ line, col, want int }{
		{1, math.MaxInt, 5}, // end of content, before CRLF
		{1, math.MaxInt - 1, 5},
		{1, math.MinInt, 2},
		{1, 1, 3},           // byte columns may fall inside a rune
		{2, math.MaxInt, 7}, // empty line
		{3, math.MaxInt, 9}, // last line
	} {
		p := Pos{Line: tc.line, Col: tc.col}
		if got := s.Offset(p); got != tc.want {
			t.Errorf("Offset(%v) = %d, want %d", p, got, tc.want)
		}
		if got := s.OffsetUnits(p, Bytes); got != tc.want {
			t.Errorf("OffsetUnits(%v, Bytes) = %d, want %d", p, got, tc.want)
		}
	}
}
