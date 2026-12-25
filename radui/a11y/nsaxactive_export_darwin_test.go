package a11y

// SetRunning stands f in for whether VoiceOver or Switch Control runs.
func SetRunning(a *Adapter, f func() bool) { a.running = f }
