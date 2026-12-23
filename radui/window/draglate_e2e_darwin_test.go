//go:build darwin

package window

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// TestCocoaLateDragE2E: the app gets a drag's move and its release
// together, so the button is up when it calls StartDrag. The drag is
// dropped where the button went up (#172). The events are posted to the
// app; the real pointer does not matter.
func TestCocoaLateDragE2E(t *testing.T) {
	needE2E(t)
	const mime = "text/plain;charset=utf-8"
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "late drag", Width: 400, Height: 300, Positioned: true, ScreenX: 60, ScreenY: 120})
		if err != nil {
			t.Error(err)
			return
		}
		w.Framebuffer().Clear(gfx.RGBA(200, 220, 255, 255))
		w.Present()
		pump(a, 500*time.Millisecond)
		num := int(w.be.(*cocoaWindow).win.SendUint("windowNumber"))
		post := func(typ uint64, x, y float64) {
			pool := darwin.PoolPush()
			defer darwin.PoolPop(pool)
			postMouse(num, typ, x, 300-y)
		}
		for _, tc := range []struct {
			name   string
			x      float64 // where the button goes up
			accept string
			action DragAction
			click  bool // a click elsewhere follows before the app polls
		}{
			{"taken", 300, mime, DragCopy, false},
			{"click after", 300, mime, DragCopy, true},
			{"refused", 300, "", DragNone, false},
			{"outside", -5000, mime, DragNone, false},
		} {
			post(evLeftDown, 100, 60)
			pump(a, 100*time.Millisecond)
			// Both wait in the queue before the app polls again.
			post(evLeftDragged, tc.x, 200)
			post(evLeftUp, tc.x, 200)
			if tc.click {
				post(evLeftDown, 60, 40)
				post(evLeftUp, 60, 40)
			}
			var evs []Event
			asked, started := false, false
			for end := time.Now().Add(time.Second); time.Now().Before(end); {
				for ev := range a.PollTimeout(10 * time.Millisecond) {
					evs = append(evs, ev)
					switch e := ev.(type) {
					case PointerEvent:
						if e.Kind == PointerMove && !asked {
							asked = true
							started = w.StartDrag(map[string][]byte{mime: []byte("late")})
						}
					case DropEvent:
						if e.Kind == DropEnter {
							w.AcceptDrop(tc.accept)
						}
					}
				}
			}
			if !asked || !started {
				t.Errorf("%s: move seen %v, StartDrag %v", tc.name, asked, started)
				continue
			}
			var drops []DropEvent
			for _, e := range findAll[DropEvent](evs) {
				if e.Kind == DropDrop {
					drops = append(drops, e)
				}
			}
			if tc.action == DragNone && len(drops) != 0 ||
				tc.action == DragCopy && (len(drops) != 1 || string(drops[0].Data) != "late" || drops[0].X != 300 || drops[0].Y != 200) {
				t.Errorf("%s: drops %+v", tc.name, drops)
			}
			if ends := findAll[DragEndEvent](evs); len(ends) != 1 || ends[0].Action != tc.action || ends[0].Kind != DragEndDropped {
				t.Errorf("%s: ends %+v, want one with action %v", tc.name, ends, tc.action)
			}
			want := 1 // the release
			if tc.click {
				want = 3
			}
			if b := findAll[ButtonEvent](evs); len(b) != want || b[0].Pressed {
				t.Errorf("%s: button events %+v, want %d, the release first", tc.name, b, want)
			}
			// A press and release that the app knows of.
			post(evLeftDown, 100, 60)
			post(evLeftUp, 100, 60)
			pump(a, 100*time.Millisecond)
			if w.StartDrag(map[string][]byte{mime: []byte("x")}) {
				t.Errorf("%s: StartDrag took a drag whose release the app was given", tc.name)
			}
		}
	})
}
