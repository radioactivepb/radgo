//go:build windows

package window

import (
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/testutil"
)

// TestWinNewWindowFrontE2E opens a second window the way apps do, on a key or
// a click in the first one, which is in front. The new window must come up
// before it and have the keyboard (#463). RADUI_E2E_FRONT is how often each way
// is tried; without it five of the ways are tried once. It takes the real mouse
// and keyboard.
func TestWinNewWindowFrontE2E(t *testing.T) {
	needWinE2E(t)
	times, _ := strconv.Atoi(os.Getenv("RADUI_E2E_FRONT"))
	times = max(times, 1)
	quick := []string{"key", "from another goroutine", "click", "menu, closed after", "tooltip, closed after"}
	plain := Options{Title: "first", Width: 700, Height: 400}
	custom := plain
	custom.CustomTitleBar = true
	bare := plain
	bare.Undecorated = true
	large := custom
	large.Maximized = true
	for _, tc := range []struct {
		name string
		o    Options
		how  string
	}{
		{"key", plain, "key"},
		{"key, custom title bar", custom, "key"},
		{"key, undecorated", bare, "key"},
		{"key, maximized", large, "key"},
		{"key, fullscreen", custom, "key fullscreen"},
		{"after the keys are up", custom, "key later"},
		{"from another goroutine", custom, "key post"},
		{"busy computer", custom, "key load"},
		{"click", custom, "click"},
		{"button release", custom, "release"},
		{"menu, closed before", custom, "menu before"},
		{"menu, closed after", custom, "menu after"},
		{"tooltip, closed after", custom, "key tooltip"},
		{"app slow to handle the key", custom, "key slow"},
		{"window hidden after", custom, "key close"},
	} {
		if os.Getenv("RADUI_E2E_FRONT") == "" && !slices.Contains(quick, tc.name) {
			continue
		}
		t.Run(tc.name, func(t *testing.T) {
			bad, wrong := 0, 0
			for i := range times {
				ok, front := newWindowFront(t, tc.o, tc.how, i)
				if !front {
					t.Logf("try %d: the first window never came to the front, not counted", i)
					wrong++
				} else if !ok {
					bad++
				}
			}
			if bad > 0 {
				t.Errorf("%d of %d new windows came up behind or without the keyboard", bad, times-wrong)
			}
			if times > 1 {
				t.Logf("%d tries, %d behind, %d not counted", times, bad, wrong)
			}
		})
	}
}

// openEvent asks for the second window from another goroutine.
type openEvent struct{}

func (openEvent) Target() *Window { return nil }

func newWindowFront(t *testing.T, o Options, how string, try int) (ok, front bool) {
	has := func(s string) bool {
		for _, f := range strings.Fields(how) {
			if f == s {
				return true
			}
		}
		return false
	}
	a := NewApp()
	if err := a.Err(); err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	first, err := a.NewWindow(o)
	if err != nil {
		t.Fatal(err)
	}
	var second, pop *Window
	hwnd := func(w *Window) win32.HWND { return w.be.(winWin).ww.hwnd }
	paint := func() {
		for _, w := range []*Window{first, second, pop} {
			if w != nil && !w.Closed() && w.NeedsFrame() && !w.FramePending() {
				w.Framebuffer().Clear(gfx.RGB(40, 90, 200))
				w.Present()
			}
		}
	}
	open := func() {
		if second != nil {
			return
		}
		if pop != nil && has("before") {
			pop.Close()
		}
		o2 := o
		o2.Title, o2.Maximized = "second", false
		if second, err = a.NewWindow(o2); err != nil {
			t.Fatal(err)
		}
		if pop != nil && !pop.Closed() {
			pop.Close()
		}
		if has("close") {
			first.Hide()
		}
	}
	later := time.Time{}
	pump := func(d time.Duration, on bool) {
		for end := time.Now().Add(d); time.Now().Before(end); {
			for e := range a.PollTimeout(10 * time.Millisecond) {
				if !on {
					continue
				}
				switch e := e.(type) {
				case openEvent:
					open()
				case KeyEvent:
					if e.Pressed && e.Key == KeyN && second == nil {
						switch {
						case has("later"):
							later = time.Now().Add(150 * time.Millisecond)
						case has("post"):
							go func() { time.Sleep(20 * time.Millisecond); a.Post(openEvent{}) }()
						case has("slow"):
							time.Sleep(400 * time.Millisecond)
							open()
						default:
							open()
						}
					}
				case ButtonEvent:
					if e.Pressed == (how == "click") && !has("key") && (pop == nil || e.Window == pop) {
						open()
					}
				}
			}
			if !later.IsZero() && time.Now().After(later) {
				later = time.Time{}
				open()
			}
			paint()
		}
	}
	pump(150*time.Millisecond, false)
	if has("fullscreen") {
		first.SetFullscreen(true)
		pump(200*time.Millisecond, false)
	}
	at := func(w *Window, x, y int32) (float64, float64) {
		r, err := win32.GetWindowRect(hwnd(w))
		if err != nil {
			t.Fatal(err)
		}
		return float64(r.Left + x), float64(r.Top + y)
	}
	// Another program's window may lie over the new one: Windows opens the
	// window of a program in the background behind the one in front.
	first.SetKeepAbove(true)
	x, y := at(first, 300, 200)
	testutil.PostMouse(testutil.MouseDown, x, y)
	testutil.PostMouse(testutil.MouseUp, x, y)
	for end := time.Now().Add(2 * time.Second); win32.GetForegroundWindow() != hwnd(first); {
		if pump(50*time.Millisecond, false); time.Now().After(end) {
			t.Logf("in front: %s", ForegroundClass())
			return false, false
		}
	}
	first.SetKeepAbove(false)
	pump(50*time.Millisecond, false)
	if has("menu") || has("tooltip") {
		pop, err = first.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 100, Y: 100, W: 40, H: 20}, Width: 200, Height: 120,
			Grab: has("menu"), Passive: has("tooltip")})
		if err != nil {
			t.Fatal(err)
		}
		pump(100*time.Millisecond, false)
	}
	if has("load") {
		stop := make(chan bool)
		defer close(stop)
		for range 2 * runtime.NumCPU() {
			go func() {
				for {
					select {
					case <-stop:
						return
					default:
					}
				}
			}()
		}
	}
	if has("key") {
		const keyN = 49
		sendKey(keyCtrl, true)
		sendKey(keyN, true)
		pump(time.Duration(try%4)*15*time.Millisecond, true) // the keys go up before or after
		sendKey(keyN, false)
		sendKey(keyCtrl, false)
	} else {
		if pop != nil {
			x, y = at(pop, 60, 60)
		}
		testutil.PostMouse(testutil.MouseDown, x, y)
		pump(30*time.Millisecond, true)
		testutil.PostMouse(testutil.MouseUp, x, y)
	}
	pump(500*time.Millisecond, true)
	if second == nil {
		t.Fatal("no second window: the key or the click didn't arrive")
	}
	above := false
	for h := win32.GetWindow(hwnd(first), 3 /* GW_HWNDPREV */); h != 0; h = win32.GetWindow(h, 3) {
		above = above || h == hwnd(second)
	}
	fg := win32.GetForegroundWindow()
	ok = fg == hwnd(second) && second.Focused() && !first.Focused() && above
	if !ok {
		t.Logf("try %d: foreground first %v, second %v; focused first %v, second %v; second above %v",
			try, fg == hwnd(first), fg == hwnd(second), first.Focused(), second.Focused(), above)
	}
	return ok, true
}
