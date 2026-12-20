package widget

import (
	"math"
	"testing"
)

// Rounding to Decimals must not overflow a value at or under Max to
// +Inf (#220).
func TestIssue220SpinBoxRoundOverflow(t *testing.T) {
	s := NewSpinBox(0, math.MaxFloat64, 0, 1, nil)
	s.Decimals = 2
	var got []float64
	s.OnChange = func(v float64) { got = append(got, v) }
	s.SetValue(1e307)
	if v := s.Value(); v != 1e307 {
		t.Errorf("SetValue(1e307): Value()=%v, field %q", v, s.field.Text())
	}
	s.SetValue(0)
	s.field.SetText("1e307")
	s.commit()
	if v := s.Value(); v != 1e307 {
		t.Errorf("typed 1e307: Value()=%v, OnChange %v, field %q", v, got, s.field.Text())
	}
	s.SetValue(math.MaxFloat64)
	if v := s.Value(); v != math.MaxFloat64 {
		t.Errorf("SetValue(MaxFloat64) = %v", v)
	}
	// Huge Decimals: no NaN, and ordinary rounding still works.
	s.Decimals = 400
	s.SetValue(0)
	if v := s.Value(); v != 0 {
		t.Errorf("Decimals 400, SetValue(0) = %v, want 0", v)
	}
	s.SetValue(1.25)
	if v := s.Value(); v != 1.25 {
		t.Errorf("Decimals 400, SetValue(1.25) = %v", v)
	}
	s.Decimals = 1
	s.SetValue(1.26)
	if v := s.Value(); v != 1.3 {
		t.Errorf("Decimals 1, SetValue(1.26) = %v, want 1.3", v)
	}
}
