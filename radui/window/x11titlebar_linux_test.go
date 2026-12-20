//go:build linux

package window

import (
	"testing"

	"git.radon.win/radon/radgo/radui/internal/x11"
)

// The release of a press the title bar took (a move, a double click)
// is dropped once; a new press the app gets forgets it, so a release
// that never came (the window manager kept the grab) does not swallow
// a later one.
func TestX11TitleBarSwallowRelease(t *testing.T) {
	ww := &x11Window{w: &Window{}}
	left := x11.InputEvent{Detail: 1}
	ww.tbar.swallow = 1 << 1 // as titleBarPress leaves it after taking a left press
	if !ww.swallowRelease(left) {
		t.Error("the taken press's release reached the app")
	}
	if ww.swallowRelease(left) {
		t.Error("a second release was dropped")
	}
	ww.tbar.swallow = 1 << 1
	if ww.titleBarPress(left) { // not a custom title bar: the app gets it
		t.Fatal("press taken")
	}
	if ww.swallowRelease(left) {
		t.Error("the release of a press the app got was dropped")
	}
	if ww.swallowRelease(x11.InputEvent{Detail: 200}) {
		t.Error("a high button's release was dropped")
	}
}
