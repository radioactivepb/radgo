package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// A Max that is off the Step grid can be reached, and the steps down
// from it miss no grid point.
func TestSliderOffGridMax(t *testing.T) {
	for _, tc := range []struct {
		min, max, step float64
		end, down      float64
	}{
		{0, 10, 3, 10, 9},
		{0, 11, 3, 11, 9},
		{0, 9, 3, 9, 6},
		{10, 0, 3, 0, 1}, // Max below Min
		{0, 0.3, 0.1, 0.3, 0.2},
	} {
		s := NewSlider(tc.min, tc.max, tc.min, nil)
		s.Step = tc.step
		r, _ := newTestRoot(t, 400, 300, Column(s))
		r.SetFocus(s)
		near := func(a, b float64) bool { return a-b < 1e-9 && b-a < 1e-9 }
		press(r, window.KeyEnd, 0)
		if !near(s.Value(), tc.end) {
			t.Errorf("%+v: End gives %v", tc, s.Value())
		}
		press(r, window.KeyRight, 0)
		if !near(s.Value(), tc.end) {
			t.Errorf("%+v: Right past End gives %v", tc, s.Value())
		}
		press(r, window.KeyLeft, 0)
		if !near(s.Value(), tc.down) {
			t.Errorf("%+v: Left from End gives %v", tc, s.Value())
		}
		press(r, window.KeyRight, 0)
		if tc.end != tc.down+tc.step && !near(s.Value(), tc.end) {
			t.Errorf("%+v: Right from the last step gives %v", tc, s.Value())
		}
	}
}
