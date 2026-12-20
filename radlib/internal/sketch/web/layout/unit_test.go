package layout

import "testing"

// TestMulDivSaturatesWhenRoundingWraps is the regression test for #273:
// a quotient of 2^64-1 that rounds up must saturate, not wrap to 0.
func TestMulDivSaturatesWhenRoundingWraps(t *testing.T) {
	// 31 * 1190112520884487201 = 2^65-1; divided by 2 = 2^64-1 rem 1.
	if got := Unit(31).MulDiv(1190112520884487201, 2); got != MaxUnit {
		t.Errorf("MulDiv = %d, want MaxUnit", got)
	}
	if got := Unit(-31).MulDiv(1190112520884487201, 2); got != MinUnit {
		t.Errorf("negative MulDiv = %d, want MinUnit", got)
	}
	if got := Unit(3).MulDiv(1, 2); got != 2 {
		t.Errorf("3*1/2 = %d, want 2 (halves away from zero)", got)
	}
	if got := Unit(-3).MulDiv(1, 2); got != -2 {
		t.Errorf("-3*1/2 = %d, want -2", got)
	}
}
