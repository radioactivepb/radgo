package window

import (
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// Windows 11's compositor has a clock that apps can wait for. It ticks for
// the fastest of the screens that change.
var procWaitForCompositorClock = win32.NewDLL("dcomp.dll").Proc("DCompositionWaitForCompositorClock")

// waitForRefresh waits until the compositor begins its next picture. It
// reports false if there is none, which both calls say at once when the
// screen is off.
func waitForRefresh() bool {
	if procWaitForCompositorClock.Find() == nil {
		const most = 250 // ms
		r, _, _ := procWaitForCompositorClock.Call(0, 0, most)
		return r == 0
	}
	return win32.DwmFlush() == nil
}
