//go:build linux

package widget

import (
	"context"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radui-go/v2/internal/testutil"
	"git.radon.win/radon/radui-go/v2/window"
)

// TestAppWindowsE2E runs RunApp on a real display: build opens a second
// window through the App, the first window closes and leaves the loop
// (and App.Roots) while the second keeps running, a function posted to
// the closed window's Root still runs, and RunApp returns nil when the
// last window closes. Run it with Xvfb:
//
//	Xvfb :99 & RADUI_E2E=1 DISPLAY=:99 go test -run AppWindowsE2E ./widget
func TestAppWindowsE2E(t *testing.T) {
	if os.Getenv(testutil.E2EEnv) == "" || os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		t.Skip("set RADUI_E2E=1 and DISPLAY to an Xvfb server or WAYLAND_DISPLAY to a compositor")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var one, two *Root
	var app *App
	var ran atomic.Bool
	stopTick := make(chan struct{})
	defer close(stopTick)
	step := 0
	var failed string
	fail := func(s string) {
		if failed == "" {
			failed = s
		}
		app.Quit()
	}
	opt := &AppOptions{Window: window.Options{Title: "one", AppID: "radui-appwindows-e2e", Width: 200, Height: 120}, Theme: testTheme(t, Light)}
	opt.OnTick = func() {
		switch step {
		case 0:
			var err error
			two, err = app.OpenWindow(window.Options{Title: "two", Width: 160, Height: 100}, func(r *Root) Widget { return NewLabel("two") })
			if err != nil {
				fail(err.Error())
				return
			}
			if rs := app.Roots(); len(rs) != 2 || rs[0] != one || rs[1] != two || app.Active() != two {
				fail("after OpenWindow: roots or active wrong")
				return
			}
			step++
		case 1:
			one.Close() // two has had a frame since OnTick opened it
			step++
		case 2:
			if !one.Window().Closed() {
				fail("first window still open after Close")
				return
			}
			if len(app.set.roots) == 1 { // shed after the closing turn
				if rs := app.Roots(); len(rs) != 1 || rs[0] != two || app.Active() != two {
					fail("after closing the first window: roots or active wrong")
					return
				}
				one.Post(func() { ran.Store(true) })
				step++
			}
		case 3:
			if ran.Load() {
				two.Close()
				step++
			}
		}
	}
	// Keep the loop turning, as a timer or network reply would: posts to
	// the first window's Root wake the loop before and after it closes.
	var tickRoot atomic.Pointer[Root]
	go func() {
		tk := time.NewTicker(10 * time.Millisecond)
		defer tk.Stop()
		for {
			select {
			case <-stopTick:
				return
			case <-tk.C:
				if r := tickRoot.Load(); r != nil {
					r.Post(func() {})
				}
			}
		}
	}()
	err := RunApp(ctx, opt, func(r *Root) Widget {
		one, app = r, r.App()
		tickRoot.Store(r)
		return NewLabel("one")
	})
	tickRoot.Store(nil)
	if failed != "" {
		t.Fatal(failed)
	}
	if err != nil {
		t.Fatalf("RunApp: %v at step %d", err, step)
	}
	if step != 4 {
		t.Fatalf("RunApp returned at step %d", step)
	}
}
