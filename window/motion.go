package window

// The desktop's reduce-motion setting, read into
// AppearanceEvent.ReduceMotion. The readers have no build tags so they
// are tested on every system.

// gnomeAnimations reads GNOME's enable-animations, a boolean: false
// asks for reduced motion. ok is false for any other value (no setting).
func gnomeAnimations(v any) (reduce, ok bool) {
	b, ok := v.(bool)
	return ok && !b, ok
}

// kdeAnimationFactor reads KDE's AnimationDurationFactor, a double that
// scales animation durations: 0 turns them off, which asks for reduced
// motion. ok is false for anything that is not a finite number of 0 or
// more.
func kdeAnimationFactor(v any) (reduce, ok bool) {
	f, isF := v.(float64)
	if !isF || !(f >= 0) || f > 1e6 {
		return false, false
	}
	return f == 0, true
}
