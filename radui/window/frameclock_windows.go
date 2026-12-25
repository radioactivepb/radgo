package window

import (
	"sync"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// Windows 11's compositor has a clock that apps can wait for. It ticks for
// the fastest of the screens that change.
var procWaitForCompositorClock = win32.NewDLL("dcomp.dll").Proc("DCompositionWaitForCompositorClock")

var (
	kernel32        = win32.NewDLL("kernel32.dll")
	procCounter     = kernel32.Proc("QueryPerformanceCounter")
	procCounterFreq = kernel32.Proc("QueryPerformanceFrequency")
	countsPerSecond = sync.OnceValue(func() (n int64) {
		procCounterFreq.Call(uintptr(unsafe.Pointer(&n)))
		return max(n, 1)
	})
)

// refreshTime is the time since the system's start. time.Now goes by the
// system's timer interrupt, which can come only 64 times a second: too
// seldom to tell the refreshes of a screen apart.
func refreshTime() time.Duration {
	var n int64
	procCounter.Call(uintptr(unsafe.Pointer(&n)))
	f := countsPerSecond()
	return time.Duration(n/f)*time.Second + time.Duration(n%f*int64(time.Second)/f)
}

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
