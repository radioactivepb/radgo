//go:build darwin

package window

import (
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// TestCocoaLookE2E changes the Mac between light and dark, as System
// Settings does, and expects an AppearanceEvent each time without the key
// window changing (#109). It runs on CI only: it changes the look of the
// whole desktop for a moment. The setter is private to SkyLight; without
// it the test skips.
func TestCocoaLookE2E(t *testing.T) {
	needE2E(t)
	if os.Getenv("CI") == "" {
		t.Skip("changes the desktop's light and dark setting; runs on CI (CI=true) only")
	}
	lib, err := ffi.Open("/System/Library/PrivateFrameworks/SkyLight.framework/SkyLight", ffi.RTLD_LAZY)
	if err != nil {
		t.Skip(err)
	}
	get, err1 := lib.Sym("SLSGetAppearanceThemeLegacy")
	set, err2 := lib.Sym("SLSSetAppearanceThemeLegacy")
	if err1 != nil || err2 != nil {
		t.Skip("no appearance setter:", err1, err2)
	}
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "look", Width: 200, Height: 100})
		if err != nil {
			t.Error(err)
			return
		}
		pump(a, 500*time.Millisecond)
		pool := darwin.PoolPush()
		defer darwin.PoolPop(pool)
		was := ffi.Call(get) & 0xff
		defer func() {
			ffi.Call(set, was)
			pump(a, 500*time.Millisecond)
		}()
		focused := w.Focused()
		for _, dark := range []uintptr{was ^ 1, was} {
			want := PreferLight
			if dark == 1 {
				want = PreferDark
			}
			ffi.Call(set, dark)
			var evs []Event
			start := time.Now()
			for a.Appearance().Scheme != want && time.Since(start) < 10*time.Second {
				evs = append(evs, pump(a, 100*time.Millisecond)...)
			}
			if a.Appearance().Scheme != want {
				t.Errorf("no AppearanceEvent 10 s after dark mode was set to %d (now %+v, a fresh look %+v)", dark, a.Appearance(), a.desk.(*cocoaDesktop).read())
				continue
			}
			t.Logf("dark %d seen after %v", dark, time.Since(start).Round(100*time.Millisecond))
			if ev, ok := find[AppearanceEvent](evs); !ok || ev.Scheme != want {
				t.Errorf("events %v hold no AppearanceEvent of scheme %v", evs, want)
			}
			if f, ok := find[FocusEvent](evs); ok || w.Focused() != focused {
				t.Errorf("the key window changed (%+v): this did not test the notification", f)
			}
		}
	})
}
