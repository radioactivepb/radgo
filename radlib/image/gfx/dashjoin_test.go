package gfx

import "testing"

// TestDashJoinsAtStart checks that the first and the last dash of a closed
// path are one, with a join, when both are drawn where it starts.
func TestDashJoinsAtStart(t *testing.T) {
	draw := func(st StrokeStyle) *Surface {
		s := NewSurface(100, 100)
		st.Width = 20
		s.Stroke(NewPath().Rect(Rect{X: 20, Y: 20, W: 60, H: 60}), st, RGB(0, 0, 0))
		return s
	}
	corner := func(s *Surface) uint8 { return s.Pix[s.Stride*12+12*4+3] }
	// The path is 240 long.
	for _, c := range []struct {
		name   string
		dash   []float64
		offset float64
		want   uint8
	}{
		{"both", []float64{40, 30}, 0, 255},
		{"both, begun before", []float64{40, 30}, 5, 255},
		{"all around", []float64{500, 10}, 0, 255},
		{"up to the start", []float64{40, 20, 40, 20, 40, 20, 60, 10}, 0, 255},
		{"only the first", []float64{40, 40}, 0, 0},
		{"only the last", []float64{40, 40}, 40, 0},
	} {
		if got := corner(draw(StrokeStyle{Dash: c.dash, DashOffset: c.offset})); got != c.want {
			t.Errorf("%s: the corner is %d, want %d", c.name, got, c.want)
		}
	}
	// A rounded join shows that it is a join, not two square ends.
	round := draw(StrokeStyle{Dash: []float64{40, 30}, Join: RoundJoin})
	if a := round.Pix[round.Stride*11+11*4+3]; a != 0 {
		t.Errorf("the corner of a round join is %d, want 0", a)
	}
	if a := round.Pix[round.Stride*14+14*4+3]; a != 255 {
		t.Errorf("a round join is %d, want 255", a)
	}
	// An open path has ends.
	s := NewSurface(100, 100)
	s.Stroke(NewPath().MoveTo(20, 20).LineTo(80, 20).LineTo(80, 80).LineTo(20, 80).LineTo(20, 20), StrokeStyle{Width: 20, Dash: []float64{40, 30}}, RGB(0, 0, 0))
	if a := corner(s); a != 0 {
		t.Errorf("the corner of an open path is %d, want 0", a)
	}
}
