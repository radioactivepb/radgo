package window

// The desktop's text size setting, read into AppearanceEvent.TextScale.
// The readers have no build tags so they are tested on every system.

// textScale reads GNOME's text-scaling-factor: a double, 1 for normal.
// Anything else, or a value outside 0.5 to 3 (GNOME's own range), is 0,
// no setting.
func textScale(v any) float64 {
	f, ok := v.(float64)
	if !ok || !(f >= 0.5 && f <= 3) {
		return 0
	}
	return f
}

// textScalePercent reads Windows' TextScaleFactor, the accessibility
// "Text size" in percent: 100 to 225, 100 for normal. Values outside
// that range are 0, no setting.
func textScalePercent(v uint32) float64 {
	if v < 100 || v > 225 {
		return 0
	}
	return float64(v) / 100
}
