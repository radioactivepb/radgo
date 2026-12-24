package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// TestLockKeysChangeNoShortcut: Space checks a Tree's row and Down opens a
// button's menu with Num Lock or Caps Lock on too (#387).
func TestLockKeysChangeNoShortcut(t *testing.T) {
	const num, lock = window.ModNumLock, window.ModCapsLock
	for _, mods := range []window.Mods{0, num, lock, num | lock} {
		tr := checkTreeNew(nil)
		r, _ := newTestRoot(t, 300, 200, tr)
		r.SetFocus(tr)
		tr.Select(0)
		press(r, window.KeySpace, mods)
		if got, _ := tr.CheckState(0); got != CheckOn {
			t.Errorf("Space with %v: %v, want checked", mods, got)
		}
		if !menuKey(&KeyEvent{Key: window.KeyDown, Pressed: true, Mods: mods}) ||
			!menuKey(&KeyEvent{Key: window.KeyDown, Pressed: true, Mods: mods | window.ModAlt}) {
			t.Errorf("Down with %v opens no menu", mods)
		}
		if menuKey(&KeyEvent{Key: window.KeyDown, Pressed: true, Mods: mods | window.ModShift}) {
			t.Errorf("Shift+Down with %v opens a menu", mods)
		}
	}
}
