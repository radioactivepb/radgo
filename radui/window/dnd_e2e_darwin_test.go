//go:build darwin

package window

import (
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// privateMime is a type only this app knows, as widget's drags of panels
// carry (#107).
const privateMime = "application/x-radui-e2e-drag"

// TestCocoaDragBetweenWindowsE2E drags with the real pointer out of a
// tool window, which is not the key window. The drag carries only a
// private type, so it stays inside the app (owndrag_darwin.go): the app
// goes on running during it, its other window can take it, and its end
// is reported with what happened (#107).
func TestCocoaDragBetweenWindowsE2E(t *testing.T) {
	needE2E(t)
	testutil.NeedMouse(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		owner, err := a.NewWindow(Options{Title: "drop here", Width: 400, Height: 300, Positioned: true, ScreenX: 60, ScreenY: 120})
		if err != nil {
			t.Error(err)
			return
		}
		tool, err := a.NewWindow(Options{Title: "drag me", Width: 200, Height: 150, Owner: owner, ToolWindow: true,
			Positioned: true, ScreenX: 560, ScreenY: 160})
		if err != nil {
			t.Error(err)
			return
		}
		for _, w := range []*Window{owner, tool} {
			w.Framebuffer().Clear(gfx.RGBA(200, 220, 255, 255))
			w.Present()
		}
		// at is the desktop point of x, y in w's content.
		at := func(w *Window, x, y float64) [2]float64 {
			pool := darwin.PoolPush()
			defer darwin.PoolPop(pool)
			cw := w.be.(*cocoaWindow)
			cr := cw.win.SendRect("contentRectForFrameRect:", cw.win.SendRect("frame"))
			ph, _ := primaryScreenHeight()
			return [2]float64{cr.Origin.X + x, ph - (cr.Origin.Y + cr.Size.H) + y}
		}
		var (
			evs         []Event
			started     bool
			refuse      bool // the owner takes nothing
			closeOnDrop bool // the tool window closes at the drop, as a dock's float does
			escape      bool // Escape is pressed over the owner
			longest     time.Duration
		)
		run := func(d time.Duration) {
			for end := time.Now().Add(d); time.Now().Before(end); {
				from := time.Now()
				polled := a.PollTimeout(10 * time.Millisecond)
				longest = max(longest, time.Since(from))
				for ev := range polled {
					evs = append(evs, ev)
					switch e := ev.(type) {
					case PointerEvent:
						if e.Window == tool && e.Kind == PointerMove && !started && len(tool.be.(*cocoaWindow).held) > 0 {
							started = tool.StartDrag(map[string][]byte{privateMime: []byte("panel")})
							if !started {
								t.Error("StartDrag refused")
							}
						}
					case DropEvent:
						if e.Window != owner {
							break
						}
						if (e.Kind == DropEnter || e.Kind == DropMove) && !refuse {
							owner.AcceptDrop(privateMime)
						}
						if e.Kind == DropMove && escape {
							escape = false
							num := int(owner.be.(*cocoaWindow).win.SendUint("windowNumber"))
							postKey(num, true, 0x35, 0, "\x1b")
							postKey(num, false, 0x35, 0, "\x1b")
						}
						if e.Kind == DropDrop && closeOnDrop {
							tool.Close()
						}
					}
				}
			}
		}
		run(300 * time.Millisecond)
		// A click makes the owner the key window (and the app active).
		c := at(owner, 200, 200)
		testutil.PostMouse(testutil.MouseMove, c[0], c[1])
		testutil.PostMouse(testutil.MouseDown, c[0], c[1])
		run(100 * time.Millisecond)
		testutil.PostMouse(testutil.MouseUp, c[0], c[1])
		run(300 * time.Millisecond)
		if b := findAll[ButtonEvent](evs); len(b) != 2 || b[0].Window != owner {
			t.Errorf("a posted click gave %+v", b)
			return
		}
		if !owner.Focused() || !tool.be.(*cocoaWindow).win.SendBool("isVisible") {
			t.Errorf("owner focused %v, tool window visible %v", owner.Focused(), tool.be.(*cocoaWindow).win.SendBool("isVisible"))
		}
		onOwner := at(owner, 100, 100)
		outside := at(owner, 200, 400) // 100 points below its content
		for _, tc := range []struct {
			name   string
			to     [2]float64
			set    *bool
			kind   DragEndKind
			action DragAction
		}{
			{"dropped", onOwner, nil, DragEndDropped, DragCopy},
			{"refused", onOwner, &refuse, DragEndDropped, DragNone},
			{"outside", outside, nil, DragEndDropped, DragNone},
			{"escape", onOwner, &escape, DragEndCancelled, DragNone},
			{"source closes", onOwner, &closeOnDrop, DragEndDropped, DragCopy},
		} {
			evs, started, longest = nil, false, 0
			if tc.set != nil {
				*tc.set = true
			}
			testutil.DragMouse(run, at(tool, 100, 75), at(tool, 100, 100), tc.to)
			run(200 * time.Millisecond)
			if tc.set != nil {
				*tc.set = false
			}
			if !started {
				t.Errorf("%s: no drag started", tc.name)
				return
			}
			if longest > time.Second {
				t.Errorf("%s: the app's loop stood still for %v", tc.name, longest)
			}
			var enter, drop *DropEvent
			for _, e := range findAll[DropEvent](evs) {
				if e.Window == owner && e.Kind == DropEnter && enter == nil {
					enter = &e
				}
				if e.Kind == DropDrop {
					drop = &e
				}
			}
			if tc.to == onOwner && (enter == nil || !slices.Equal(enter.Mimes, []string{privateMime})) {
				t.Errorf("%s: the owner saw %+v", tc.name, enter)
			}
			if (drop != nil) != (tc.action == DragCopy) {
				t.Errorf("%s: drop %+v", tc.name, drop)
			} else if drop != nil && (drop.Window != owner || drop.Mime != privateMime || string(drop.Data) != "panel" ||
				abs64(drop.X-100) > 2 || abs64(drop.Y-100) > 2) {
				t.Errorf("%s: drop %+v, want the panel at 100,100", tc.name, *drop)
			}
			ends := findAll[DragEndEvent](evs)
			if len(ends) != 1 || ends[0].Window != tool || ends[0].Kind != tc.kind || ends[0].Action != tc.action {
				t.Errorf("%s: ends %+v, want one, %v with action %v", tc.name, ends, tc.kind, tc.action)
			} else if e := ends[0]; tc.name == "outside" &&
				(!e.ScreenKnown || abs64(float64(e.ScreenX)-outside[0]) > 2 || abs64(float64(e.ScreenY)-outside[1]) > 2) {
				t.Errorf("%s: ended at %d,%d (%v), want %v", tc.name, e.ScreenX, e.ScreenY, e.ScreenKnown, outside)
			}
			if tool.Closed() != (tc.name == "source closes") {
				t.Errorf("%s: tool window closed: %v", tc.name, tool.Closed())
			}
			if k := findAll[KeyEvent](evs); len(k) != 0 {
				t.Errorf("%s: the app saw the drag's Escape: %+v", tc.name, k)
			}
			// Every press the app saw is released (ButtonEvent).
			if b := findAll[ButtonEvent](evs); len(b) != 2 || !b[0].Pressed || b[1].Pressed {
				t.Errorf("%s: button events %+v", tc.name, b)
			}
		}
	})
}
