package a11y

import "testing"

// TestAnnounceExists: Adapter has Announce on every platform, so code
// that calls it builds everywhere (#299). No build tag on purpose.
func TestAnnounceExists(t *testing.T) {
	var a *Adapter
	_ = a.Announce
}
