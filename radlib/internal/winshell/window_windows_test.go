//go:build windows

package winshell

import (
	"context"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// The window's thread and the window itself are per-monitor DPI aware
// though the test binary declares no awareness (radgo #113).
func TestWindowDPIAware(t *testing.T) {
	user32 := win32.NewDLL("user32.dll")
	fromWindow, awareness := user32.Proc("GetWindowDpiAwarenessContext"), user32.Proc("GetAwarenessFromDpiAwarenessContext")
	if fromWindow.Find() != nil || awareness.Find() != nil {
		t.Skip("needs Windows 10 1607")
	}
	w, err := Start(0, func(uint32, uintptr, uintptr) (uintptr, bool) { return 0, false })
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close(nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err = w.Call(ctx, func() error {
		c, _, _ := fromWindow.Call(uintptr(w.HWND()))
		if a, _, _ := awareness.Call(c); a != 2 { // DPI_AWARENESS_PER_MONITOR_AWARE
			t.Errorf("window DPI awareness = %d, want 2", int32(a))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
