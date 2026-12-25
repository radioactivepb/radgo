package window

// NSEventPhase bits, as -[NSEvent phase] and momentumPhase give them.
const (
	nsPhaseBegan     = 1 << 0
	nsPhaseChanged   = 1 << 2
	nsPhaseEnded     = 1 << 3
	nsPhaseCancelled = 1 << 4
	nsPhaseMayBegin  = 1 << 5

	nsPhaseOver = nsPhaseEnded | nsPhaseCancelled
)

// cocoaScroll says what a macOS scroll wheel event is: whether to report
// it, and the ScrollEvent's End and Momentum. moved says that it has a
// delta. *fingers holds whether the app has been told of a touchpad
// scroll whose fingers are still down, so that fingers that only rested
// there send no End.
//
// A wheel's events have neither phase. A touchpad gesture's have a phase
// until the fingers leave, and what the system scrolls on after that has
// a momentum phase.
func cocoaScroll(phase, momentumPhase uint64, moved bool, fingers *bool) (end, momentum, report bool) {
	switch {
	case momentumPhase != 0:
		return false, true, moved
	case phase&nsPhaseOver != 0:
		end = *fingers || moved
		*fingers = false
		return end, end, end
	case phase != 0 && moved:
		*fingers = true
	}
	return false, false, moved
}
