package widget

import (
	"image"
	"image/color"
	"math"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// zoomViewImage is a w×h picture: red left half, blue right half.
func zoomViewImage(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.RGBA{255, 0, 0, 255}
			if x >= w/2 {
				c = color.RGBA{0, 0, 255, 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

// zoomViewRoot shows a ZoomView of a w×h image filling a vw×vh window,
// and counts its OnChange calls.
func zoomViewRoot(t *testing.T, w, h, vw, vh int) (*Root, *testHost, *ZoomView, *int) {
	t.Helper()
	v := NewZoomView()
	v.SetImage(zoomViewImage(w, h))
	n := new(int)
	v.OnChange = func() { *n++ }
	r, host := newTestRoot(t, vw, vh, v)
	if b := v.Bounds(); b.W != float64(vw) || b.H != float64(vh) {
		t.Fatalf("view bounds %v, want %dx%d", b, vw, vh)
	}
	return r, host, v, n
}

func zoomViewNear(a, b gfx.Point) bool {
	return math.Abs(a.X-b.X) < 1e-6 && math.Abs(a.Y-b.Y) < 1e-6
}

func TestZoomViewFitsAndKeepsFit(t *testing.T) {
	r, host, v, n := zoomViewRoot(t, 200, 100, 100, 100)
	if v.Zoom() != 0.5 || v.Center() != (gfx.Point{X: 100, Y: 50}) {
		t.Fatalf("contain: zoom %v centre %v", v.Zoom(), v.Center())
	}
	if f, ok := v.Fitted(); f != FitContain || !ok {
		t.Errorf("Fitted() = %v, %v", f, ok)
	}
	// The picture is centred: its top edge is at y 25.
	if p := v.ContentToView(gfx.Point{}); p != (gfx.Point{X: 0, Y: 25}) {
		t.Errorf("content origin at %v", p)
	}
	host.w, host.h = 400, 100
	r.Layout()
	if v.Zoom() != 1 {
		t.Errorf("after resize zoom %v, want 1 (still fitted)", v.Zoom())
	}
	v.SetFit(FitCover)
	if v.Zoom() != 2 { // max(400/200, 100/100)
		t.Errorf("cover zoom %v, want 2", v.Zoom())
	}
	v.SetFit(FitNone)
	if v.Zoom() != 1 {
		t.Errorf("FitNone zoom %v", v.Zoom())
	}
	v.SetFit(FitFill)
	if f, _ := v.Fitted(); f != FitContain {
		t.Errorf("FitFill taken as %v", f)
	}
	if *n != 0 {
		t.Errorf("OnChange called %d times for app calls and resizes", *n)
	}
}

func TestZoomViewMapsBothWays(t *testing.T) {
	_, _, v, _ := zoomViewRoot(t, 200, 100, 100, 80)
	v.SetZoom(3)
	v.SetCenter(gfx.Point{X: 70, Y: 40})
	for rot := 0; rot < 360; rot += 90 {
		v.SetRotation(rot)
		if v.Rotation() != rot {
			t.Fatalf("Rotation() = %d, want %d", v.Rotation(), rot)
		}
		for _, p := range []gfx.Point{{}, {X: 10, Y: 20}, {X: 199, Y: 99}} {
			if q := v.ViewToContent(v.ContentToView(p)); !zoomViewNear(p, q) {
				t.Errorf("rot %d: %v -> %v", rot, p, q)
			}
		}
		// The transform painting uses agrees with ContentToView.
		p := gfx.Point{X: 33, Y: 17}
		if a, b := v.contentTransform().Apply(p), v.ContentToView(p); !zoomViewNear(a, b) {
			t.Errorf("rot %d: transform %v, ContentToView %v", rot, a, b)
		}
	}
	v.SetRotation(-90)
	if v.Rotation() != 270 {
		t.Errorf("SetRotation(-90) gives %d", v.Rotation())
	}
	v.SetRotation(130)
	if v.Rotation() != 90 {
		t.Errorf("SetRotation(130) gives %d", v.Rotation())
	}
}

func TestZoomViewRotationFits(t *testing.T) {
	_, _, v, _ := zoomViewRoot(t, 200, 100, 100, 100)
	v.SetRotation(90)
	if v.Zoom() != 0.5 {
		t.Errorf("rotated contain zoom %v", v.Zoom())
	}
	// Turned clockwise, the content's top left corner is at the top
	// right of the picture, which is 50 wide and centred.
	if p := v.ContentToView(gfx.Point{}); !zoomViewNear(p, gfx.Point{X: 75, Y: 0}) {
		t.Errorf("content origin at %v", p)
	}
}

func TestZoomViewCtrlWheelZoomsAboutPointer(t *testing.T) {
	r, _, v, n := zoomViewRoot(t, 200, 100, 100, 100)
	at := gfx.Point{X: 20, Y: 50}
	under := v.ViewToContent(at)
	r.Handle(window.ScrollEvent{X: at.X, Y: at.Y, DY: -2, Mods: window.ModCtrl})
	if want := 0.5 * zoomStep * zoomStep; math.Abs(v.Zoom()-want) > 1e-9 {
		t.Errorf("zoom %v, want %v", v.Zoom(), want)
	}
	if got := v.ContentToView(under); !zoomViewNear(got, at) {
		t.Errorf("point under the pointer moved to %v", got)
	}
	if *n != 1 {
		t.Errorf("OnChange called %d times, want 1", *n)
	}
	if _, ok := v.Fitted(); ok {
		t.Error("still fitted after a zoom")
	}
	// A touchpad Ctrl+scroll zooms smoothly.
	z := v.Zoom()
	r.Handle(window.ScrollEvent{X: 50, Y: 50, DY: -1, Precise: true, Mods: window.ModCtrl})
	if v.Zoom() <= z || v.Zoom() > z*1.1 {
		t.Errorf("precise zoom %v from %v", v.Zoom(), z)
	}
}

func TestZoomViewWheelPansAndBubbles(t *testing.T) {
	_, _, v, n := zoomViewRoot(t, 200, 100, 100, 100)
	// Fitted, nothing can pan: the scroll is left to the parent.
	if v.Event(&PointerEvent{Kind: PointerScroll, Scroll: gfx.Point{Y: 1}}) {
		t.Error("a scroll that cannot pan was taken")
	}
	if *n != 0 {
		t.Error("OnChange for nothing")
	}
	v.SetZoom(2) // 400×200 in 100×100
	c := v.Center()
	if !v.Event(&PointerEvent{Kind: PointerScroll, Scroll: gfx.Point{Y: 1}}) {
		t.Fatal("wheel did not pan")
	}
	if got := v.Center(); got.Y != c.Y+zoomPanStep/2 || got.X != c.X {
		t.Errorf("centre %v, want %v moved %v down", got, c, zoomPanStep/2)
	}
	// Shift turns the wheel sideways.
	v.Event(&PointerEvent{Kind: PointerScroll, Scroll: gfx.Point{Y: 1}, Mods: window.ModShift})
	if got := v.Center(); got.X != c.X+zoomPanStep/2 {
		t.Errorf("shift-wheel centre %v", got)
	}
	if *n != 2 {
		t.Errorf("OnChange called %d times, want 2", *n)
	}
	// WheelZooms makes the wheel zoom instead.
	v.WheelZooms = true
	z := v.Zoom()
	v.Event(&PointerEvent{Kind: PointerScroll, Pos: gfx.Point{X: 50, Y: 50}, Scroll: gfx.Point{Y: -1}})
	if v.Zoom() != z*zoomStep {
		t.Errorf("WheelZooms: zoom %v from %v", v.Zoom(), z)
	}
}

func TestZoomViewInsideScrollViewLetsPageScroll(t *testing.T) {
	v := NewZoomView()
	v.SetImage(zoomViewImage(100, 100))
	col := Column(WithSize(v, 100, 100), WithSize(NewSpacer(), 100, 400))
	sv := NewScrollView(col)
	r, _ := newTestRoot(t, 100, 200, sv)
	r.Handle(window.ScrollEvent{X: 50, Y: 50, DY: 1})
	r.Frame() // finish the glide
	for range 50 {
		r.Frame()
	}
	if sv.Offset().Y == 0 {
		t.Error("the page did not scroll under a fitted ZoomView")
	}
}

func TestZoomViewClampsPan(t *testing.T) {
	_, _, v, _ := zoomViewRoot(t, 200, 100, 100, 100)
	v.SetZoom(2)
	v.SetCenter(gfx.Point{X: -1000, Y: 1000})
	// The 400×200 picture covers the view: its left and bottom edges
	// are at the view's.
	if p := v.ContentToView(gfx.Point{X: 0, Y: 100}); p != (gfx.Point{X: 0, Y: 100}) {
		t.Errorf("corner at %v", p)
	}
	// Zoomed out, a small picture is centred whatever the centre asked.
	v.SetZoom(0.25)
	if v.Zoom() != 0.5 {
		t.Errorf("zoomed below the fit: %v", v.Zoom())
	}
	v.SetCenter(gfx.Point{X: 0, Y: 0})
	if v.Center() != (gfx.Point{X: 100, Y: 50}) {
		t.Errorf("centre %v", v.Center())
	}
	v.SetZoom(1e9)
	if v.Zoom() != DefaultZoomViewMax {
		t.Errorf("max zoom %v", v.Zoom())
	}
	v.MaxZoom, v.MinZoom = 3, 0.01
	v.SetZoom(1e9)
	if v.Zoom() != 3 {
		t.Errorf("MaxZoom 3: %v", v.Zoom())
	}
	v.SetZoom(0.001)
	if v.Zoom() != 0.01 {
		t.Errorf("MinZoom 0.01: %v", v.Zoom())
	}
}

func TestZoomViewIgnoresBadNumbers(t *testing.T) {
	_, _, v, n := zoomViewRoot(t, 200, 100, 100, 100)
	z, c := v.Zoom(), v.Center()
	v.SetZoom(math.NaN())
	v.SetZoom(math.Inf(1))
	v.ZoomAt(2, gfx.Point{X: math.NaN()})
	v.SetCenter(gfx.Point{X: math.Inf(-1)})
	if v.Zoom() != z || v.Center() != c {
		t.Errorf("bad numbers changed the view: %v %v", v.Zoom(), v.Center())
	}
	v.Event(&GestureEvent{Kind: window.GesturePinchBegin, Scale: 1})
	v.Event(&GestureEvent{Kind: window.GesturePinchUpdate, Scale: math.NaN(), Delta: gfx.Point{}})
	if math.IsNaN(v.Zoom()) || math.IsNaN(v.Center().X) {
		t.Error("NaN pinch scale reached the view")
	}
	v.SetCanvas(Size{W: math.Inf(1), H: 10}, func(*Painter, gfx.Rect) {})
	if v.ContentSize() != (Size{}) {
		t.Errorf("infinite canvas kept: %v", v.ContentSize())
	}
	if *n != 0 {
		t.Errorf("OnChange called %d times", *n)
	}
}

func TestZoomViewPinch(t *testing.T) {
	r, _, v, n := zoomViewRoot(t, 200, 100, 100, 100)
	at := gfx.Point{X: 30, Y: 50}
	under := v.ViewToContent(at)
	r.Handle(window.GestureEvent{Kind: window.GesturePinchBegin, X: at.X, Y: at.Y, Scale: 1})
	r.Handle(window.GestureEvent{Kind: window.GesturePinchUpdate, X: at.X, Y: at.Y, Scale: 4})
	r.Handle(window.GestureEvent{Kind: window.GesturePinchEnd, X: at.X, Y: at.Y, Scale: 4})
	if v.Zoom() != 2 {
		t.Errorf("zoom %v, want 2", v.Zoom())
	}
	if got := v.ContentToView(under); !zoomViewNear(got, at) {
		t.Errorf("pinch centre moved to %v", got)
	}
	if *n != 1 {
		t.Errorf("OnChange called %d times, want 1", *n)
	}
}

func TestZoomViewTouchPinchAndPan(t *testing.T) {
	r, _, v, n := zoomViewRoot(t, 200, 100, 200, 200)
	f := &fingers{r: r}
	f.down_(1, 80, 100)
	f.down_(2, 120, 100)
	f.move(2, 160, 100)
	f.move(1, 40, 100) // three times as far apart
	f.up(2, 160, 100)
	f.up(1, 40, 100)
	if z := v.Zoom(); math.Abs(z-3) > 1e-9 {
		t.Fatalf("zoom %v, want 3", z)
	}
	// One finger pans: the content follows it.
	c := v.Center()
	f.down_(1, 100, 100)
	f.move(1, 100, 80)
	f.move(1, 100, 60)
	f.up(1, 100, 60)
	if got := v.Center(); !(got.Y > c.Y) {
		t.Errorf("finger pan up: centre %v from %v", got, c)
	}
	if *n < 2 {
		t.Errorf("OnChange called %d times", *n)
	}
}

func TestZoomViewDragPans(t *testing.T) {
	r, host, v, n := zoomViewRoot(t, 200, 100, 100, 100)
	v.SetZoom(2)
	c := v.Center()
	move(r, 50, 50)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: 50, Y: 50})
	move(r, 30, 40)
	if host.cursor != window.CursorMove {
		t.Errorf("cursor %v while dragging", host.cursor)
	}
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: 30, Y: 40})
	// The picture moved 20 left and 10 up with the pointer: the view
	// shows 10 and 5 content units further right and down.
	if got := v.Center(); got != (gfx.Point{X: c.X + 10, Y: c.Y + 5}) {
		t.Errorf("centre %v, want %v plus (10, 5)", got, c)
	}
	if *n != 1 {
		t.Errorf("OnChange called %d times, want 1", *n)
	}
}

func TestZoomViewDoubleClick(t *testing.T) {
	_, _, v, n := zoomViewRoot(t, 200, 100, 100, 100)
	dbl := func(x, y float64) {
		v.Event(&PointerEvent{Kind: PointerDown, Button: window.ButtonLeft, Clicks: 2, Pos: gfx.Point{X: x, Y: y}})
		v.Event(&PointerEvent{Kind: PointerUp, Button: window.ButtonLeft, Clicks: 2, Pos: gfx.Point{X: x, Y: y}})
	}
	dbl(20, 50)
	if v.Zoom() != 1 {
		t.Errorf("double click zoom %v, want 1", v.Zoom())
	}
	dbl(20, 50)
	if _, ok := v.Fitted(); !ok || v.Zoom() != 0.5 {
		t.Errorf("second double click: zoom %v, fitted %v", v.Zoom(), ok)
	}
	if *n != 2 {
		t.Errorf("OnChange called %d times, want 2", *n)
	}
}

func TestZoomViewKeys(t *testing.T) {
	r, _, v, n := zoomViewRoot(t, 200, 100, 100, 100)
	v.Focus()
	press(r, window.KeyEqual, window.ModShift) // "+"
	if v.Zoom() != 0.5*zoomStep {
		t.Errorf("+ zoom %v", v.Zoom())
	}
	press(r, window.KeyMinus, 0)
	if v.Zoom() != 0.5 {
		t.Errorf("- zoom %v", v.Zoom())
	}
	press(r, window.Key1, 0)
	if v.Zoom() != 1 {
		t.Errorf("1: zoom %v", v.Zoom())
	}
	c := v.Center()
	press(r, window.KeyRight, 0)
	if v.Center().X != c.X+zoomPanStep {
		t.Errorf("Right: centre %v from %v", v.Center(), c)
	}
	press(r, window.KeyHome, 0)
	if p := v.ContentToView(gfx.Point{}); p.X != 0 {
		t.Errorf("Home: content's left edge at %v", p)
	}
	press(r, window.KeyEnd, 0)
	if p := v.ContentToView(gfx.Point{X: 200}); p.X != 100 {
		t.Errorf("End: content's right edge at %v", p)
	}
	press(r, window.Key0, 0)
	if _, ok := v.Fitted(); !ok {
		t.Error("0 did not fit")
	}
	was := *n
	press(r, window.KeyEqual, window.ModCtrl) // left to the app
	if v.Zoom() != 0.5 || *n != was {
		t.Errorf("Ctrl+= zoomed: %v", v.Zoom())
	}
	if was != 7 {
		t.Errorf("OnChange called %d times, want 7", was)
	}
}

func TestZoomViewHomeEndRTL(t *testing.T) {
	r, _, v, _ := zoomViewRoot(t, 200, 100, 100, 100)
	r.SetDirection(DirRTL)
	r.Layout()
	v.SetZoom(1)
	v.Focus()
	press(r, window.KeyHome, 0)
	if p := v.ContentToView(gfx.Point{X: 200}); p.X != 100 {
		t.Errorf("RTL Home: content's right edge at %v, want 100", p.X)
	}
	press(r, window.KeyEnd, 0)
	if p := v.ContentToView(gfx.Point{}); p.X != 0 {
		t.Errorf("RTL End: content's left edge at %v, want 0", p.X)
	}
	// Arrows are physical.
	c := v.Center()
	press(r, window.KeyRight, 0)
	if v.Center().X != c.X+zoomPanStep {
		t.Errorf("RTL Right: centre %v from %v", v.Center(), c)
	}
}

func TestZoomViewAccess(t *testing.T) {
	r, _, v, n := zoomViewRoot(t, 200, 100, 100, 100)
	v.SetLabel("Photo")
	tr := r.AccessTree("w")
	nd := find(tr, a11y.RoleImage, "Photo")
	if nd == nil || nd.Value == nil {
		t.Fatal("no image node with a value")
	}
	if nd.Value.Now != 0.5 || nd.Value.Text != "50%" || nd.Value.Min != 0.5 || nd.Value.Max != DefaultZoomViewMax {
		t.Errorf("value %+v", *nd.Value)
	}
	r.HandleAccess(a11y.Request{Node: nd.ID, Kind: a11y.SetValue, Number: 2})
	if v.Zoom() != 2 {
		t.Errorf("SetValue 2: zoom %v", v.Zoom())
	}
	r.HandleAccess(a11y.Request{Node: nd.ID, Kind: a11y.DoAction, Action: a11y.Increment})
	if v.Zoom() != 2*zoomStep {
		t.Errorf("Increment: zoom %v", v.Zoom())
	}
	if v.AccessRequest(-1, a11y.Request{Kind: a11y.SetValue, Number: math.NaN()}) {
		t.Error("NaN value taken")
	}
	if *n != 2 {
		t.Errorf("OnChange called %d times, want 2", *n)
	}
	tr = r.AccessTree("w")
	if nd = find(tr, a11y.RoleImage, "Photo"); nd == nil || nd.Value.Text != "250%" {
		t.Errorf("value after zoom: %+v", nd)
	}
}

func TestZoomViewPaintsImage(t *testing.T) {
	r, host, v, _ := zoomViewRoot(t, 4, 2, 100, 100)
	v.PixelGrid = true
	fb := host.Framebuffer()
	r.Paint(fb)
	// Fitted, 4×2 pixels at zoom 25: the left half red, the right blue,
	// in a band from y 25 to 75.
	px := func(x, y int) color.RGBA { return fb.At(x, y).(color.RGBA) }
	if c := px(20, 40); c.R < 200 || c.B > 50 {
		t.Errorf("left half %v, want red", c)
	}
	if c := px(80, 40); c.B < 200 || c.R > 50 {
		t.Errorf("right half %v, want blue", c)
	}
	if c := px(20, 10); c.R > 200 && c.B < 50 {
		t.Errorf("above the picture %v is red", c)
	}
	// Unsmoothed: the pixel just left of the middle is pure red.
	if c := px(49, 60); c.R < 250 || c.B > 5 {
		t.Errorf("pixel next to the edge %v, want pure red", c)
	}
	// The grid line between the first two pixels (x 25) is not red.
	if c := px(25, 60); c == px(12, 60) {
		t.Errorf("no grid line at x 25: %v", c)
	}
}

func TestZoomViewCanvas(t *testing.T) {
	v := NewZoomView()
	var vis gfx.Rect
	calls := 0
	v.SetCanvas(Size{W: 1000, H: 1000}, func(p *Painter, visible gfx.Rect) {
		calls++
		vis = visible
		p.Fill(gfx.Rect{X: 500, Y: 500, W: 10, H: 10}, gfx.RGB(0, 255, 0))
	})
	r, host := newTestRoot(t, 100, 100, v)
	v.SetZoom(10)
	v.SetCenter(gfx.Point{X: 505, Y: 505})
	fb := host.Framebuffer()
	r.Paint(fb)
	if calls == 0 {
		t.Fatal("canvas not painted")
	}
	if want := (gfx.Rect{X: 500, Y: 500, W: 10, H: 10}); !zoomViewNear(gfx.Point{X: vis.X, Y: vis.Y}, gfx.Point{X: want.X, Y: want.Y}) || math.Abs(vis.W-10) > 1e-9 {
		t.Errorf("visible %v, want %v", vis, want)
	}
	if c := fb.At(50, 50).(color.RGBA); c.G < 250 || c.R > 5 {
		t.Errorf("centre %v, want green", c)
	}
	// Growing the canvas keeps a moved view.
	v.SetCanvas(Size{W: 2000, H: 2000}, v.paint)
	if v.Zoom() != 10 || v.Center() != (gfx.Point{X: 505, Y: 505}) {
		t.Errorf("SetCanvas moved the view: %v %v", v.Zoom(), v.Center())
	}
}

func TestZoomViewEmpty(t *testing.T) {
	v := NewZoomView()
	n := 0
	v.OnChange = func() { n++ }
	r, host := newTestRoot(t, 100, 100, v)
	v.Focus()
	press(r, window.KeyEqual, 0)
	press(r, window.KeyHome, 0)
	r.Handle(window.ScrollEvent{X: 50, Y: 50, DY: 1, Mods: window.ModCtrl})
	r.Paint(host.Framebuffer())
	r.AccessTree("w")
	if n != 0 {
		t.Errorf("OnChange called %d times with no content", n)
	}
	var zero ZoomView // not usable, but must not panic on reads
	_ = zero.ViewToContent(gfx.Point{X: 1})
}

// TestZoomViewEdgeScrollBubbles: at the edge, rounding error left by
// the clamp after a turn and a fractional zoom must not count as a pan,
// or the scroll is swallowed and OnChange fires for a non-move.
func TestZoomViewEdgeScrollBubbles(t *testing.T) {
	for rot := 0; rot < 360; rot += 90 {
		r, _, v, n := zoomViewRoot(t, 1000, 700, 333, 211)
		v.SetRotation(rot)
		v.SetZoom(1.37)
		v.SetCenter(gfx.Point{X: 123.456, Y: 77.7})
		scroll := &PointerEvent{Kind: PointerScroll, Scroll: gfx.Point{X: 0.37, Y: 0.73}, Precise: true}
		for i := 0; i < 500; i++ {
			v.Event(scroll)
		}
		*n = 0
		c := v.Center()
		if took := v.Event(scroll); took || *n != 0 || v.Center() != c {
			t.Errorf("rot %d: scroll at the edge took=%v, OnChange %d, centre %v -> %v", rot, took, *n, c, v.Center())
		}
		// A pinch that does not move or zoom is no edit either.
		at := gfx.Point{X: 50, Y: 40}
		r.Handle(window.GestureEvent{Kind: window.GesturePinchBegin, X: at.X, Y: at.Y, Scale: 1})
		r.Handle(window.GestureEvent{Kind: window.GesturePinchUpdate, X: at.X, Y: at.Y, Scale: 1})
		r.Handle(window.GestureEvent{Kind: window.GesturePinchEnd, X: at.X, Y: at.Y, Scale: 1})
		if *n != 0 || v.Center() != c {
			t.Errorf("rot %d: still pinch: OnChange %d, centre %v -> %v", rot, *n, c, v.Center())
		}
	}
}

// TestZoomViewRefitUsesFit: double click and 0 go back to the app's fit.
func TestZoomViewRefitUsesFit(t *testing.T) {
	r, _, v, _ := zoomViewRoot(t, 200, 100, 100, 100)
	v.SetFit(FitCover)
	cover := v.Zoom()
	v.SetZoom(3)
	v.Event(&PointerEvent{Kind: PointerDown, Button: window.ButtonLeft, Clicks: 2, Pos: gfx.Point{X: 20, Y: 50}})
	if f, ok := v.Fitted(); !ok || f != FitCover || v.Zoom() != cover {
		t.Errorf("double click: fit %v %v zoom %v, want FitCover zoom %v", f, ok, v.Zoom(), cover)
	}
	v.SetZoom(3)
	r.SetFocus(v)
	v.Event(&KeyEvent{Key: window.Key0, Pressed: true})
	if f, ok := v.Fitted(); !ok || f != FitCover || v.Zoom() != cover {
		t.Errorf("key 0: fit %v %v zoom %v, want FitCover zoom %v", f, ok, v.Zoom(), cover)
	}
}
