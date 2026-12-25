package widget

import "math"

// scrollSteps counts the steps that scrolling makes in a widget whose
// value moves in whole steps.
type scrollSteps struct{ rest float64 } // the part of a step still to come

// take returns the steps e makes, with the sign of e.Scroll.Y. A wheel
// event is one step. A touchpad or a smooth wheel sends many small
// events (Precise), which add up to a step per line (a notch, 10 pixels
// of a touchpad), the unit of Scroll. A flick does not go on (Momentum).
func (s *scrollSteps) take(e *PointerEvent) int {
	y := e.Scroll.Y
	switch {
	case y == 0 || math.IsNaN(y):
		return 0
	case e.Momentum:
		// The system scrolling on by itself would run a value far past
		// where the fingers left it.
		s.rest = 0
		return 0
	case !e.Precise:
		s.rest = 0
		return int(math.Copysign(1, y))
	case s.rest*y < 0:
		s.rest = 0 // a turn back counts from here
	}
	s.rest += y
	// The slack makes up for the error in a sum of fractions.
	n := math.Trunc(s.rest + math.Copysign(1e-9, y))
	s.rest -= n
	return int(max(-100, min(n, 100)))
}
