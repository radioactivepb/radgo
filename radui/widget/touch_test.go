package widget

import (
	"image"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// fingers feeds a Root touch events the way package window reports
// them: the first finger down is also the pointer.
type fingers struct {
	r       *Root
	down    int
	primary int
	emu     bool
}

func (f *fingers) down_(id int, x, y float64) {
	f.r.Handle(window.TouchEvent{Kind: window.TouchDown, ID: id, X: x, Y: y})
	f.down++
	if f.down == 1 {
		f.primary, f.emu = id, true
		f.r.Handle(window.PointerEvent{Kind: window.PointerMove, X: x, Y: y})
		f.r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: y})
	}
}

func (f *fingers) move(id int, x, y float64) {
	f.r.Handle(window.TouchEvent{Kind: window.TouchMove, ID: id, X: x, Y: y})
	if f.emu && id == f.primary {
		f.r.Handle(window.PointerEvent{Kind: window.PointerMove, X: x, Y: y})
	}
}

func (f *fingers) up(id int, x, y float64) {
	f.r.Handle(window.TouchEvent{Kind: window.TouchUp, ID: id, X: x, Y: y})
	f.down--
	if f.emu && id == f.primary {
		f.emu = false
		f.r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: x, Y: y})
		f.r.Handle(window.PointerEvent{Kind: window.PointerLeave, X: x, Y: y})
	}
}

// tallButtons is a scroll view of 20 buttons 50 high; clicked counts
// clicks of each.
func tallButtons(clicked []int) *ScrollView {
	col := Column()
	for i := range 20 {
		col.Add(WithSize(NewButton("b", func() { clicked[i]++ }), 100, 50))
	}
	col.WithGap(0)
	return NewScrollView(col)
}

func TestTouchTapClicks(t *testing.T) {
	clicked := make([]int, 20)
	r, _ := newTestRoot(t, 200, 300, tallButtons(clicked))
	f := &fingers{r: r}
	f.down_(1, 20, 20)
	f.move(1, 22, 23) // within the slop
	f.up(1, 22, 23)
	if clicked[0] != 1 {
		t.Errorf("tap clicked %v", clicked[:3])
	}
}

func TestTouchPanAndGlide(t *testing.T) {
	clicked := make([]int, 20)
	sv := tallButtons(clicked)
	r, _ := newTestRoot(t, 200, 300, sv)
	now := time.Now()
	r.clock = func() time.Time { return now }
	f := &fingers{r: r}
	f.down_(1, 20, 200)
	for y := 190.0; y >= 100; y -= 10 {
		now = now.Add(10 * time.Millisecond)
		f.move(1, 20, y)
	}
	if off := sv.Offset().Y; off < 95 || off > 105 {
		t.Errorf("offset after a 100 px pan: %v", off)
	}
	f.up(1, 20, 100)
	for i := range clicked {
		if clicked[i] != 0 {
			t.Fatalf("the pan clicked button %d", i)
		}
	}
	before := sv.Offset().Y
	for range 60 {
		now = now.Add(16 * time.Millisecond)
		r.runAnims(now)
	}
	if after := sv.Offset().Y; after <= before+50 {
		t.Errorf("no glide after a fast pan: %v then %v", before, after)
	}
	if len(r.anims) != 0 && r.touch.glide != nil {
		// still gliding after a second is fine only if it is slow
		if v := r.touch.vel; v.Y > 100 {
			t.Errorf("glide still fast after a second: %v", v)
		}
	}
	// A new finger stops the glide.
	f.down_(2, 20, 100)
	if r.touch.glide != nil {
		t.Error("a touch did not stop the glide")
	}
	f.up(2, 20, 100)
}

func TestTouchDragWhereNothingScrolls(t *testing.T) {
	var v float64
	s := NewSlider(0, 100, 0, func(x float64) { v = x })
	r, _ := newTestRoot(t, 200, 40, WithSize(s, 200, 40))
	f := &fingers{r: r}
	f.down_(1, 5, 20)
	f.move(1, 100, 20)
	f.move(1, 150, 20)
	if v < 50 {
		t.Errorf("a finger drag on a slider moved it to %v", v)
	}
	f.up(1, 150, 20)
}

func TestTouchLongPressContextMenu(t *testing.T) {
	asked := 0
	b := NewButton("b", nil)
	b.ContextMenu = func() []*MenuItem { asked++; return []*MenuItem{{Label: "Copy"}} }
	r, _ := newTestRoot(t, 200, 100, WithSize(b, 100, 40))
	now := time.Now()
	r.clock = func() time.Time { return now }
	layers := len(r.layers)
	f := &fingers{r: r}
	f.down_(1, 20, 20)
	now = now.Add(600 * time.Millisecond)
	r.runTimers(now)
	if asked != 1 || len(r.layers) <= layers {
		t.Fatalf("long press: menu asked %d times, %d layers", asked, len(r.layers))
	}
	f.up(1, 20, 20) // the release is dropped: the menu stays open
	if len(r.layers) <= layers {
		t.Error("the finger's release closed the menu")
	}
}

func zoomImage() *Image {
	im := NewImage(image.NewRGBA(image.Rect(0, 0, 200, 200)))
	im.Zoomable = true
	return im
}

func TestTouchPinchZoomsImage(t *testing.T) {
	im := zoomImage()
	r, _ := newTestRoot(t, 200, 200, WithSize(im, 200, 200))
	f := &fingers{r: r}
	f.down_(1, 80, 100)
	f.down_(2, 120, 100)
	f.move(2, 160, 100)
	f.move(1, 40, 100) // the fingers are now 120 apart: 3 times
	if z := im.Zoom(); z < 2.9 || z > 3.1 {
		t.Errorf("zoom %v, want 3", z)
	}
	f.up(2, 160, 100)
	f.up(1, 40, 100)
	if r.touch.pinchW != nil || len(r.touch.pts) != 0 {
		t.Error("pinch state left behind")
	}
}

func TestTouchpadPinch(t *testing.T) {
	im := zoomImage()
	var other []window.Event
	r, _ := newTestRoot(t, 300, 200, Row(WithSize(im, 200, 200), WithSize(NewSpacer(), 100, 200)))
	r.OnEvent = func(e window.Event) { other = append(other, e) }
	r.Handle(window.GestureEvent{Kind: window.GesturePinchBegin, X: 100, Y: 100, Scale: 1})
	r.Handle(window.GestureEvent{Kind: window.GesturePinchUpdate, X: 100, Y: 100, Scale: 2})
	r.Handle(window.GestureEvent{Kind: window.GesturePinchEnd, X: 100, Y: 100, Scale: 2})
	if z := im.Zoom(); z != 2 {
		t.Errorf("zoom %v, want 2", z)
	}
	if len(other) != 0 {
		t.Errorf("a pinch the image took reached OnEvent: %v", other)
	}
	// Over the spacer nothing zooms: the app gets the pinch.
	r.Handle(window.GestureEvent{Kind: window.GesturePinchBegin, X: 250, Y: 100, Scale: 1})
	r.Handle(window.GestureEvent{Kind: window.GesturePinchUpdate, X: 250, Y: 100, Scale: 3})
	r.Handle(window.GestureEvent{Kind: window.GesturePinchEnd, X: 250, Y: 100, Scale: 3})
	if len(other) != 3 || im.Zoom() != 2 {
		t.Errorf("unused pinch: OnEvent got %d events, zoom %v", len(other), im.Zoom())
	}
}

func TestImageZoomPanClamped(t *testing.T) {
	im := zoomImage()
	newTestRoot(t, 200, 200, WithSize(im, 200, 200))
	im.SetZoom(100)
	if im.Zoom() != MaxZoom {
		t.Errorf("zoom %v, want MaxZoom", im.Zoom())
	}
	im.pan = gfx.Point{X: 1e6, Y: -1e6}
	im.clampPan()
	if m := (200*MaxZoom - 200) / 2.0; im.pan.X != m || im.pan.Y != -m {
		t.Errorf("pan %v, want ±%v", im.pan, m)
	}
	im.SetZoom(1)
	if im.pan != (gfx.Point{}) {
		t.Errorf("pan %v at zoom 1", im.pan)
	}
	im.SetImage(nil)
	if im.Zoom() != 1 {
		t.Error("SetImage kept the zoom")
	}
}

// TestTouchCancelDoesNotClick checks that a finger the system cancels
// (a compositor gesture, an edge swipe) does not click the button under
// it: the window's emulated release and leave after the TouchCancel are
// dropped and the press is cancelled. From review 2, B1.
func TestTouchCancelDoesNotClick(t *testing.T) {
	clicked := make([]int, 20)
	r, _ := newTestRoot(t, 200, 300, tallButtons(clicked))
	f := &fingers{r: r}
	f.down_(1, 20, 20)
	r.Handle(window.TouchEvent{Kind: window.TouchCancel, ID: 1, X: 20, Y: 20})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: 20, Y: 20})
	r.Handle(window.PointerEvent{Kind: window.PointerLeave, X: 20, Y: 20})
	f.down, f.emu = 0, false
	if clicked[0] != 0 {
		t.Errorf("a cancelled touch clicked the button %d times", clicked[0])
	}
	// The next tap still clicks.
	f.down_(2, 20, 20)
	f.up(2, 20, 20)
	if clicked[0] != 1 {
		t.Errorf("a tap after the cancel clicked %d times, want 1", clicked[0])
	}
}

// TestLostTouchUpKillsLeftClicks: a finger whose TouchUp never comes
// (its popup window closed under it) does not leave the Root dropping
// later taps and mouse clicks (#302).
func TestLostTouchUpKillsLeftClicks(t *testing.T) {
	clicked := make([]int, 20)
	r, _ := newTestRoot(t, 200, 300, tallButtons(clicked))
	f := &fingers{r: r}
	f.down_(1, 20, 20) // finger 1 goes down (emulated press too) ...
	// ... and its TouchUp is lost. Later a second finger taps button 2.
	g := &fingers{r: r}
	g.down_(2, 20, 120)
	g.up(2, 20, 120)
	// And then the mouse clicks button 3.
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: 20, Y: 170})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: 20, Y: 170})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: 20, Y: 170})
	if clicked[2] != 1 {
		t.Errorf("tap after a lost TouchUp: clicked %v, want button 2 once", clicked[:4])
	}
	if clicked[3] != 1 {
		t.Errorf("mouse click after a lost TouchUp: clicked %v, want button 3 once", clicked[:4])
	}
	if clicked[0] != 0 {
		t.Errorf("the lost finger's press clicked: %v", clicked[:4])
	}
	if tt := &r.touch; len(tt.pts) != 0 || tt.emu || tt.claimed {
		t.Errorf("state afterwards: pts=%d emu=%v claimed=%v", len(tt.pts), tt.emu, tt.claimed)
	}
}

// TestMouseNotDroppedWhileFingerStuck: while a claimed finger is (or
// seems) down, the mouse elsewhere still clicks (#302).
func TestMouseNotDroppedWhileFingerStuck(t *testing.T) {
	clicked := make([]int, 20)
	r, _ := newTestRoot(t, 200, 300, tallButtons(clicked))
	f := &fingers{r: r}
	f.down_(1, 20, 200)
	for y := 190.0; y >= 150; y -= 10 {
		f.move(1, 20, y) // pans: the finger is claimed; its TouchUp is lost
	}
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: 30, Y: 20})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: 30, Y: 20})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: 30, Y: 20})
	n := 0
	for _, c := range clicked {
		n += c
	}
	if n != 1 {
		t.Errorf("mouse click with a stuck claimed finger: clicked %v, want one", clicked)
	}
}

// TestHoverSticksAfterPan: after a pan the window's emulated
// PointerLeave goes through, so nothing stays hovered (#306).
func TestHoverSticksAfterPan(t *testing.T) {
	clicked := make([]int, 20)
	r, _ := newTestRoot(t, 200, 300, tallButtons(clicked))
	f := &fingers{r: r}
	f.down_(1, 20, 200)
	for y := 190.0; y >= 100; y -= 10 {
		f.move(1, 20, y)
	}
	f.up(1, 20, 100)
	if len(r.hover) != 0 {
		t.Errorf("after the finger lifted, %d widgets are still hovered, innermost %T", len(r.hover), r.hover[len(r.hover)-1])
	}
	for i, c := range clicked {
		if c != 0 {
			t.Errorf("pan clicked button %d", i)
		}
	}
}
