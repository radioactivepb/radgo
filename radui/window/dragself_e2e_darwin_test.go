//go:build darwin

package window

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// TestCocoaDragSelfE2E drags text and a picture, which other apps could
// take too, with the real pointer and drops them on the window they came
// from: the app goes on running while the pointer is over its window, and
// gets the drop, also after a detour over the desktop (#123).
func TestCocoaDragSelfE2E(t *testing.T) {
	needE2E(t)
	testutil.NeedMouse(t)
	var pic bytes.Buffer
	if err := png.Encode(&pic, image.NewNRGBA(image.Rect(0, 0, 100, 60))); err != nil {
		t.Fatal(err)
	}
	const utf8 = "text/plain;charset=utf-8"
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "drag in me", Width: 400, Height: 300, Positioned: true, ScreenX: 60, ScreenY: 120})
		if err != nil {
			t.Error(err)
			return
		}
		w.Framebuffer().Clear(gfx.RGBA(200, 220, 255, 255))
		w.Present()
		cw := w.be.(*cocoaWindow)
		at := func(x, y float64) [2]float64 {
			pool := darwin.PoolPush()
			defer darwin.PoolPop(pool)
			cr := cw.win.SendRect("contentRectForFrameRect:", cw.win.SendRect("frame"))
			ph, _ := primaryScreenHeight()
			return [2]float64{cr.Origin.X + x, ph - (cr.Origin.Y + cr.Size.H) + y}
		}
		var (
			evs     []Event
			started bool
			pressed bool // as the app was told: a flick's release waits behind its moves
			accept  string
			longest time.Duration
			begun   time.Time
			trace   strings.Builder // of evs, for a failure
		)
		run := func(d time.Duration) {
			for end := time.Now().Add(d); time.Now().Before(end); {
				from := time.Now()
				polled := a.PollTimeout(10 * time.Millisecond)
				longest = max(longest, time.Since(from))
				for ev := range polled {
					evs = append(evs, ev)
					ms := time.Since(begun).Milliseconds()
					switch e := ev.(type) {
					case ButtonEvent:
						fmt.Fprintf(&trace, "\n%d pressed %v %.0f,%.0f", ms, e.Pressed, e.X, e.Y)
						pressed = e.Pressed
					case PointerEvent:
						fmt.Fprintf(&trace, "\n%d pointer %v %.0f,%.0f", ms, e.Kind, e.X, e.Y)
						if e.Kind == PointerMove && !started && pressed {
							started = w.StartDrag(map[string][]byte{"text/plain": []byte("row"), "image/png": pic.Bytes()})
							if !started {
								t.Error("StartDrag refused")
							}
						}
					case DropEvent:
						fmt.Fprintf(&trace, "\n%d %v %.0f,%.0f, %d bytes of %q", ms, e.Kind, e.X, e.Y, len(e.Data), e.Mime)
						if e.Kind == DropEnter || e.Kind == DropMove {
							w.AcceptDrop(accept)
						}
					}
				}
			}
		}
		run(500 * time.Millisecond)
		from, to, out := at(100, 60), at(300, 200), at(300, 0)
		out[1] = 3 // the menu bar, where no other app takes a drop
		right := at(520, 150)
		// AppKit takes up to a second on a slow Mac to hand a drag back, so
		// these stay over the window for longer before the release.
		inside := [][2]float64{at(200, 200), at(300, 100), at(200, 100), at(250, 150)}
		path := func(parts ...[][2]float64) [][2]float64 { return slices.Concat(parts...) }
		last := [][2]float64{to}
		// AppKit gets the drag when the pointer rests: a path stays where a
		// point is there twice.
		back := path([][2]float64{from, out, out}, inside, last)
		for _, tc := range []struct {
			name   string
			path   [][2]float64
			accept string
			data   string
			enters int
			given  int  // sessions of AppKit's, -1 for any
			atOnce bool // released when AppKit may not have noticed that the drag is back
		}{
			{"text", [][2]float64{from, at(130, 80), to}, utf8, "row", 1, 0, false},
			{"picture", [][2]float64{from, at(130, 80), to}, "image/png", pic.String(), 1, 0, false},
			{"refused", [][2]float64{from, at(130, 80), to}, "", "", 1, 0, false},
			{"out and back", back, utf8, "row", 2, 1, false},
			{"out and back, refused", back, "", "", 2, 1, false},
			{"out and back, let go at once", [][2]float64{from, out, out, to}, utf8, "row", 2, 1, true},
			{"out and back, refused at once", [][2]float64{from, out, out, to}, "", "", 2, 1, true},
			{"out and back twice", path([][2]float64{from, out, out}, inside, [][2]float64{out, out}, inside, last), utf8, "row", 3, 2, false},
			// The end of the first session is told while the second runs.
			// Inside for about 0.2 s: AppKit does not notice a visit of
			// a few hundredths, and the app needs none then.
			{"grazing the edge", path([][2]float64{from, right, right, at(340, 150), right, right, at(530, 150), at(540, 155), at(530, 150), at(540, 155)}, inside, last), utf8, "row", 3, 2, false},
			{"out and back without a rest", path([][2]float64{from, out}, inside, last), utf8, "row", 2, -1, false},
			{"again", [][2]float64{from, at(130, 80), to}, utf8, "row", 1, 0, false},
		} {
			evs, started, longest, accept = nil, false, 0, tc.accept
			trace.Reset()
			begun = time.Now()
			failed := false
			failf := func(format string, args ...any) {
				failed = true
				t.Errorf(format, args...)
			}
			sessions := cw.b.dnd.sessions
			testutil.DragMouse(run, tc.path...)
			run(500 * time.Millisecond)
			if !started {
				failf("%s: no drag started", tc.name)
				return
			}
			t.Logf("%s: the app's loop stood still for at most %v", tc.name, longest)
			if tc.enters == 1 && longest > 500*time.Millisecond {
				failf("%s: the app's loop stood still for %v", tc.name, longest)
			}
			enters, moves := 0, 0
			var drops []DropEvent
			for _, e := range findAll[DropEvent](evs) {
				switch e.Kind {
				case DropEnter:
					enters, moves = enters+1, 0
				case DropMove:
					moves++ // since it entered
				case DropDrop:
					drops = append(drops, e)
				}
			}
			missed := tc.atOnce && enters == 1 && len(drops) == 0 // nothing took it
			if missed {
				t.Logf("%s: released before AppKit saw the window", tc.name)
			} else if enters != tc.enters || moves < 3 && !tc.atOnce {
				failf("%s: entered %d times, then %d moves; want %d times and the drag followed", tc.name, enters, moves, tc.enters)
			}
			action := DragNone
			if tc.accept != "" && !missed {
				action = DragCopy
				if len(drops) != 1 || drops[0].Mime != tc.accept || string(drops[0].Data) != tc.data ||
					abs64(drops[0].X-300) > 2 || abs64(drops[0].Y-200) > 2 {
					failf("%s: %d drops, want one at 300,200 of %s", tc.name, len(drops), tc.accept)
				}
			} else if len(drops) != 0 {
				failf("%s: dropped, though not accepted", tc.name)
			}
			ends := findAll[DragEndEvent](evs)
			if len(ends) != 1 || ends[0].Window != w || ends[0].Kind != DragEndDropped || ends[0].Action != action || !ends[0].ScreenKnown {
				failf("%s: ends %+v, want one, dropped with action %v", tc.name, ends, action)
			}
			if b := findAll[ButtonEvent](evs); len(b) != 2 || !b[0].Pressed || b[1].Pressed {
				failf("%s: button events %+v", tc.name, b)
			}
			if n := cw.b.dnd.sessions - sessions; n != tc.given && tc.given >= 0 {
				failf("%s: given to AppKit %d times, want %d", tc.name, n, tc.given)
			}
			dragging := false
			for _, ev := range evs {
				switch e := ev.(type) {
				case DropEvent:
					dragging = e.Kind != DropDrop
				case DragEndEvent:
					dragging = false
				case PointerEvent:
					if dragging && e.Kind != PointerLeave {
						failf("%s: %+v during the drag", tc.name, e)
					}
				}
			}
			if k := findAll[KeyEvent](evs); len(k) != 0 {
				failf("%s: key events %+v", tc.name, k)
			}
			if cw.b.dnd.own != nil || cw.b.dnd.out != nil {
				failf("%s: a drag is left over", tc.name)
			}
			if failed {
				t.Logf("%s: what the app was told, in ms:%s", tc.name, trace.String())
			}
		}

		// Out to the menu bar, which takes nothing, and released at once:
		// the session must not wait for another release. Without a rest
		// after the first move the button is up before the app starts the
		// drag, which may then never be AppKit's (#172).
		for _, tc := range []struct {
			name string
			rest time.Duration
		}{{"flick", 100 * time.Millisecond}, {"flick at once", 0}} {
			evs, started, longest, accept = nil, false, 0, utf8
			sessions := cw.b.dnd.sessions
			bar := [2]float64{from[0] + 200, 3}
			done := make(chan struct{})
			go func() {
				defer close(done)
				testutil.PostMouse(testutil.MouseMove, from[0], from[1])
				time.Sleep(100 * time.Millisecond)
				testutil.PostMouse(testutil.MouseDown, from[0], from[1])
				time.Sleep(100 * time.Millisecond)
				testutil.PostMouse(testutil.MouseDrag, from[0]+10, from[1])
				time.Sleep(tc.rest)
				testutil.PostMouse(testutil.MouseDrag, from[0]+100, from[1]/2)
				testutil.PostMouse(testutil.MouseDrag, bar[0], bar[1])
				testutil.PostMouse(testutil.MouseUp, bar[0], bar[1])
				time.Sleep(1500 * time.Millisecond)
			}()
			for over := false; !over; {
				run(20 * time.Millisecond)
				select {
				case <-done:
					over = true
				default:
				}
			}
			n := cw.b.dnd.sessions - sessions
			t.Logf("%s: started %v, given to AppKit %d times, the app's loop stood still for at most %v", tc.name, started, n, longest)
			if n > 1 || n != 1 && tc.rest > 0 {
				t.Errorf("%s: given to AppKit %d times, want 1", tc.name, n)
			}
			if ends := findAll[DragEndEvent](evs); longest > time.Second || len(ends) != 1 || ends[0].Action != DragNone {
				t.Errorf("%s: ends %+v, loop still for %v; want one end that nothing took", tc.name, ends, longest)
			}
		}
	})
}
