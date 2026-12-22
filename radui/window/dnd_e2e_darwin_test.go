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
// and rows carry (#107).
const privateMime = "application/x-radui-e2e-drag"

// registeredTypes lists the pasteboard types a window's view takes.
func registeredTypes(cw *cocoaWindow) []string {
	var out []string
	ts := cw.view.Send("registeredDraggedTypes")
	for i := range int(ts.SendUint("count")) {
		out = append(out, ts.Send("objectAtIndex:", i).GoString())
	}
	return out
}

// TestCocoaOwnDragTypesE2E: AppKit shows a window only the drags that
// carry a type its view registered for, so the types of the app's own
// drags are registered on every window, open now or later, and read
// back as the MIME types they were (#107).
func TestCocoaOwnDragTypesE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		pool := darwin.PoolPush()
		defer darwin.PoolPop(pool)
		first, err := a.NewWindow(Options{Title: "first", Width: 200, Height: 100})
		if err != nil {
			t.Error(err)
			return
		}
		b := first.be.(*cocoaWindow).b
		typ := mimePasteboardType(privateMime)
		if typ == "" {
			t.Error("no pasteboard type for a private MIME type")
			return
		}
		t.Logf("%s is %s, read back as %q", privateMime, typ, pasteboardMime(typ))
		if slices.Contains(registeredTypes(first.be.(*cocoaWindow)), typ) {
			t.Error("registered before any drag")
		}
		b.registerOwnTypes(map[string]string{typ: privateMime, "public.png": MimePNG})
		second, err := a.NewWindow(Options{Title: "second", Width: 200, Height: 100, Owner: first, ToolWindow: true})
		if err != nil {
			t.Error(err)
			return
		}
		for _, w := range []*Window{first, second} {
			got := registeredTypes(w.be.(*cocoaWindow))
			for _, want := range append([]string{typ}, dragTypes...) {
				if !slices.Contains(got, want) {
					t.Errorf("%s: %s is not registered", w.be.(*cocoaWindow).win.Send("title").GoString(), want)
				}
			}
		}
		if m := b.dragMimeOf(typ); m != privateMime {
			t.Errorf("read back as %q, want %q", m, privateMime)
		}
		if len(b.dnd.own) != 1 {
			t.Errorf("own types %v", b.dnd.own)
		}
	})
}

// TestCocoaDragBetweenWindowsE2E drags with the real pointer from a tool
// window, which is not the key window, onto its owner. The drag carries
// only a private type. The first drop leaves the tool window open, the
// second closes it before AppKit reports the drag's end, as a dock does
// with a float whose only panel it took (#107).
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
			cw := w.be.(*cocoaWindow)
			cr := cw.win.SendRect("contentRectForFrameRect:", cw.win.SendRect("frame"))
			ph, _ := primaryScreenHeight()
			return [2]float64{cr.Origin.X + x, ph - (cr.Origin.Y + cr.Size.H) + y}
		}
		var evs []Event
		started, closeOnDrop := false, false
		run := func(d time.Duration) {
			end := time.Now().Add(d)
			for time.Now().Before(end) {
				for ev := range a.PollTimeout(10 * time.Millisecond) {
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
						if e.Window == owner && (e.Kind == DropEnter || e.Kind == DropMove) {
							owner.AcceptDrop(privateMime)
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
		for _, closeOnDrop = range []bool{false, true} {
			evs, started = nil, false
			testutil.DragMouse(run, at(tool, 100, 75), at(tool, 100, 100), at(owner, 100, 100))
			for end := time.Now().Add(3 * time.Second); time.Now().Before(end); run(50 * time.Millisecond) {
				if _, ok := find[DragEndEvent](evs); ok {
					break
				}
				if tool.Closed() && time.Until(end) < 2*time.Second {
					break // AppKit had a second to end the drag
				}
			}
			if !started {
				t.Error("no drag started")
				return
			}
			var kinds []DropKind
			var drop DropEvent
			for _, e := range findAll[DropEvent](evs) {
				if e.Window != owner {
					continue
				}
				if e.Kind == DropEnter && !slices.Equal(e.Mimes, []string{privateMime}) {
					t.Errorf("offered %q", e.Mimes)
				}
				if e.Kind == DropDrop {
					drop = e
				}
				kinds = append(kinds, e.Kind)
			}
			if drop.Mime != privateMime || string(drop.Data) != "panel" || abs64(drop.X-100) > 2 || abs64(drop.Y-100) > 2 {
				t.Errorf("close %v: drop %+v, want the panel at 100,100; drop events %v", closeOnDrop, drop, kinds)
			}
			end, ok := find[DragEndEvent](evs)
			if closeOnDrop {
				if ok || !tool.Closed() {
					t.Errorf("end %+v, %v; tool closed %v", end, ok, tool.Closed())
				}
				if v := a.be.(*cocoaBackend).dnd.srcView; v != 0 {
					t.Error("AppKit did not report the drag's end to the closed window's view")
				}
				break
			}
			if !ok || end.Window != tool || end.Action == DragNone || end.Kind != DragEndDropped {
				t.Errorf("end %+v, %v; want a drop from the tool window", end, ok)
			}
			if h := tool.be.(*cocoaWindow).held; len(h) != 0 {
				t.Errorf("buttons %v still held after the drag", h)
			}
		}
	})
}
