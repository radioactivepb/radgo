package helper

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/remote"
)

// The helper draws on windows of an app that knows of the screen's scale. If
// it didn't itself, scrolled content would be drawn too small there.
func TestScaleKnown(t *testing.T) {
	user32 := win32.NewDLL("user32.dll")
	context, awareness := user32.Proc("GetThreadDpiAwarenessContext"), user32.Proc("GetAwarenessFromDpiAwarenessContext")
	if context.Find() != nil {
		t.Skip("this Windows has one scale for all")
	}
	if d, err := system.Open(remote.Options{Software: true}); err == nil {
		d.Close()
	}
	c, _, _ := context.Call()
	if got, _, _ := awareness.Call(c); got != 2 {
		t.Errorf("DPI awareness %d, want 2 (per monitor)", int32(got))
	}
}
