package window

import (
	"strconv"
	"strings"
)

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
// motion. xdg-desktop-portal-kde may pass it on as the kdeglobals text
// ("0", "0.5"), so a string holding a number is read too. ok is false
// for anything that is not a finite number of 0 or more.
func kdeAnimationFactor(v any) (reduce, ok bool) {
	var f float64
	switch x := v.(type) {
	case float64:
		f = x
	case string:
		var err error
		if f, err = strconv.ParseFloat(strings.TrimSpace(x), 64); err != nil {
			return false, false
		}
	default:
		return false, false
	}
	if !(f >= 0) || f > 1e6 {
		return false, false
	}
	return f == 0, true
}

// portalReducedMotion reads the settings portal's standard
// org.freedesktop.appearance reduced-motion key (xdg-desktop-portal
// 1.21 and later), a uint32: 1 asks for reduced motion and any other
// value means no preference. ok is false for a value of another type.
func portalReducedMotion(v any) (reduce, ok bool) {
	u, isU := v.(uint32)
	return isU && u == 1, isU
}
