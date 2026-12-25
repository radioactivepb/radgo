package widget

import (
	"fmt"
	"math"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// uiScaleTree is a small window of text, controls and a list.
func uiScaleTree() Widget {
	l := NewList(40, func(i int) string { return fmt.Sprint("row ", i) })
	l.Grow = 1
	return Column(
		NewLabel("Zoom"),
		Row(NewButton("OK", nil), NewCheckbox("Check", nil), NewTextField("field")),
		l,
	).WithPadding(Pad(8))
}

// A Root zoomed by z on a host of scale s paints exactly what an
// unzoomed Root paints on a host of scale s·z and 1/z the size: the UI
// scale composes with the window's scale.
func TestUIScaleComposesWithHostScale(t *testing.T) {
	for _, c := range []struct {
		w, h        int
		scale, zoom float64
	}{
		{400, 300, 1, 2},
		{300, 240, 1.25, 1.5}, // 1.875 device pixels per logical pixel
		{360, 240, 1.5, 0.5},
		{400, 320, 2, 1.25},
	} {
		t.Run(fmt.Sprint(c.scale, "x", c.zoom), func(t *testing.T) {
			zh := newTestHost(c.w, c.h)
			zh.scale = c.scale
			zr := NewRoot(zh, testTheme(t, Light))
			zr.SetUIScale(c.zoom)
			zr.SetContent(uiScaleTree())

			ph := newTestHost(int(float64(c.w)/c.zoom), int(float64(c.h)/c.zoom))
			ph.scale = c.scale * c.zoom
			pr := NewRoot(ph, testTheme(t, Light))
			pr.SetContent(uiScaleTree())

			if got, want := zr.windowRect(), pr.windowRect(); got != want {
				t.Fatalf("zoomed window %v, want %v", got, want)
			}
			if err := zr.Frame(); err != nil {
				t.Fatal(err)
			}
			if err := pr.Frame(); err != nil {
				t.Fatal(err)
			}
			if zh.fb.W != ph.fb.W || zh.fb.H != ph.fb.H {
				t.Fatalf("framebuffers %dx%d and %dx%d", zh.fb.W, zh.fb.H, ph.fb.W, ph.fb.H)
			}
			if n, at := diffPixels(zh.fb, ph.fb); n > 0 {
				t.Errorf("%d pixels differ, first at %s", n, at)
			}
		})
	}
}

func TestUIScaleSteps(t *testing.T) {
	r, _ := newTestRoot(t, 200, 100, NewLabel("x"))
	var seen []float64
	r.OnUIScaleChange = func(f float64) { seen = append(seen, f) }
	if r.UIScale() != 1 || r.zoom() != 1 {
		t.Fatalf("default scale %v, zoom %v", r.UIScale(), r.zoom())
	}
	var ups []float64
	for i := 0; i < 10; i++ {
		r.ZoomIn()
		ups = append(ups, r.UIScale())
	}
	if want := []float64{1.1, 1.25, 1.5, 1.75, 2, 2.5, 3, 3, 3, 3}; fmt.Sprint(ups) != fmt.Sprint(want) {
		t.Errorf("zoom in: %v, want %v", ups, want)
	}
	r.ResetZoom()
	var downs []float64
	for i := 0; i < 7; i++ {
		r.ZoomOut()
		downs = append(downs, r.UIScale())
	}
	if want := []float64{0.9, 0.8, 0.75, 0.67, 0.5, 0.5, 0.5}; fmt.Sprint(downs) != fmt.Sprint(want) {
		t.Errorf("zoom out: %v, want %v", downs, want)
	}
	// Off the ladder, the next step in each direction.
	r.SetUIScale(1.3)
	r.ZoomIn()
	if r.UIScale() != 1.5 {
		t.Errorf("zoom in from 1.3: %v", r.UIScale())
	}
	r.SetUIScale(1.3)
	r.ZoomOut()
	if r.UIScale() != 1.25 {
		t.Errorf("zoom out from 1.3: %v", r.UIScale())
	}
	// Bad values.
	for _, c := range []struct{ in, want float64 }{
		{math.NaN(), 1}, {0, 1}, {-2, 1}, {math.Inf(1), 1}, {10, MaxUIScale}, {0.1, MinUIScale}, {1.2, 1.2},
	} {
		r.SetUIScale(c.in)
		if r.UIScale() != c.want {
			t.Errorf("SetUIScale(%v): %v, want %v", c.in, r.UIScale(), c.want)
		}
	}
	// OnUIScaleChange is called for changes only.
	seen = nil
	r.SetUIScale(1.2)
	r.SetUIScale(1.5)
	r.SetUIScale(1.5)
	if fmt.Sprint(seen) != "[1.5]" {
		t.Errorf("OnUIScaleChange saw %v, want [1.5]", seen)
	}
}

// The window's logical size, layout and pointer positions follow the
// UI scale; positions from the host are divided by it.
func TestUIScaleLayoutAndInput(t *testing.T) {
	clicks := 0
	b := NewButton("Press", func() { clicks++ })
	f := NewTextField("")
	r, h := newTestRoot(t, 400, 300, Column(NewLabel("top"), b, f).WithAlign(AlignStart))
	r.SetUIScale(2)
	if c := r.Content().WidgetBase().Rect(); c.W != 200 || c.H != 150 {
		t.Fatalf("content %v, want 200x150", c)
	}
	br := b.WindowRect()
	// A click at the button's centre in the host's pixels.
	click(r, (br.X+br.W/2)*2, (br.Y+br.H/2)*2)
	if clicks != 1 {
		t.Fatalf("clicks %d, want 1", clicks)
	}
	// The button's centre taken as host pixels is half way there, on
	// the label above it.
	click(r, br.X+br.W/2, br.Y+br.H/2)
	if clicks != 1 {
		t.Fatalf("a click at the button's unzoomed place pressed it")
	}
	// A drop lands where the host says, in its pixels.
	fr := f.WindowRect()
	fx, fy := (fr.X+fr.W/2)*2, (fr.Y+fr.H/2)*2
	r.Handle(window.DropEvent{Kind: window.DropEnter, X: fr.X + fr.W/2, Y: fr.Y + fr.H/2, Mimes: []string{"text/plain"}})
	if r.DropTarget() != nil {
		t.Errorf("drop target %v at the field's unzoomed place", r.DropTarget())
	}
	r.Handle(window.DropEvent{Kind: window.DropMove, X: fx, Y: fy})
	if r.DropTarget() != f {
		t.Fatalf("drop target %v, want the field", r.DropTarget())
	}
	r.Handle(window.DropEvent{Kind: window.DropDrop, X: fx, Y: fy, Mime: "text/plain", Data: []byte("dropped")})
	if f.Text() != "dropped" {
		t.Errorf("field %q after the drop", f.Text())
	}
	// The host's framebuffer is still the host's size times its scale.
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	if h.fb.W != 400 || h.fb.H != 300 {
		t.Errorf("framebuffer %dx%d", h.fb.W, h.fb.H)
	}
	// Back to 1: the layout follows at once, and the pointer stays
	// where it is on screen.
	move(r, 100, 60)
	if p := r.Pointer(); p.X != 50 || p.Y != 30 {
		t.Errorf("pointer %v, want 50,30", p)
	}
	r.ResetZoom()
	if c := r.Content().WidgetBase().Rect(); c.W != 400 || c.H != 300 {
		t.Fatalf("content after reset %v, want 400x300", c)
	}
	if p := r.Pointer(); p.X != 100 || p.Y != 60 {
		t.Errorf("pointer after reset %v, want 100,60", p)
	}
}

func TestUIScaleKeys(t *testing.T) {
	r, _ := newTestRoot(t, 200, 100, NewTextField(""))
	press(r, window.KeyEqual, window.ModPrimary)
	if r.UIScale() != 1 {
		t.Fatalf("zoom keys work while ZoomKeys is off: %v", r.UIScale())
	}
	r.ZoomKeys = true
	steps := []struct {
		key  window.Key
		mods window.Mods
		want float64
	}{
		{window.KeyEqual, window.ModPrimary, 1.1},
		{window.KeyEqual, window.ModPrimary | window.ModShift, 1.25}, // "+" on US layouts
		{window.KeyKPAdd, window.ModPrimary | window.ModNumLock, 1.5},
		{window.KeyMinus, window.ModPrimary, 1.25},
		{window.KeyKPSubtract, window.ModPrimary, 1.1},
		{window.Key0, window.ModPrimary, 1},
		{window.KeyKPAdd, window.ModPrimary, 1.1},
		{window.KeyKP0, window.ModPrimary, 1},
		{window.KeyEqual, 0, 1},                                 // no modifier: typed text
		{window.KeyMinus, window.ModPrimary | window.ModAlt, 1}, // other modifiers
	}
	for _, s := range steps {
		press(r, s.key, s.mods)
		if r.UIScale() != s.want {
			t.Fatalf("%v with %v: scale %v, want %v", s.key, s.mods, r.UIScale(), s.want)
		}
	}
	// OnKey and widgets see the key first.
	r.OnKey = func(e *KeyEvent) bool { return e.Key == window.KeyEqual }
	press(r, window.KeyEqual, window.ModPrimary)
	if r.UIScale() != 1 {
		t.Errorf("OnKey took the key, but the scale is %v", r.UIScale())
	}
}

// The desktop's text size multiplies the user's scale only while the
// Root follows the system and the app opted in with FollowTextScale.
func TestUIScaleDesktopTextScale(t *testing.T) {
	r, _ := newTestRoot(t, 400, 300, NewLabel("x"))
	var seen []float64
	r.OnUIScaleChange = func(f float64) { seen = append(seen, f) }
	r.Handle(window.AppearanceEvent{TextScale: 1.25})
	if r.zoom() != 1 || r.windowRect().W != 400 {
		t.Fatalf("default: zoom %v, width %v; the text scale must not zoom the UI", r.zoom(), r.windowRect().W)
	}
	r.FollowTextScale = true
	r.Layout()
	if r.zoom() != 1.25 || r.UIScale() != 1 {
		t.Fatalf("zoom %v, user scale %v; want 1.25 and 1", r.zoom(), r.UIScale())
	}
	if w := r.windowRect().W; w != 320 {
		t.Errorf("window width %v, want 320", w)
	}
	r.SetUIScale(2)
	if r.zoom() != 2.5 {
		t.Errorf("zoom %v, want 2.5", r.zoom())
	}
	r.SetUIScale(3)
	if r.zoom() != MaxUIScale {
		t.Errorf("zoom %v, want it held at %v", r.zoom(), MaxUIScale)
	}
	r.SetUIScale(1)
	r.Handle(window.AppearanceEvent{}) // the desktop no longer says
	if r.zoom() != 1 {
		t.Errorf("zoom %v after the desktop dropped its text scale", r.zoom())
	}
	if fmt.Sprint(seen) != "[2 3 1]" {
		t.Errorf("OnUIScaleChange saw %v; the desktop's changes must not call it", seen)
	}
	// Not followed while FollowSystem is off.
	r.SetFollowSystem(false)
	r.Handle(window.AppearanceEvent{TextScale: 1.5})
	if r.zoom() != 1 {
		t.Errorf("zoom %v with FollowSystem off", r.zoom())
	}
}

// Following the system, then not, drops the desktop's text scale at
// once, whichever way FollowSystem is turned off.
func TestUIScaleFollowOnThenOff(t *testing.T) {
	for _, how := range []string{"SetFollowSystem", "field+Frame", "field+event"} {
		r, _ := newTestRoot(t, 400, 300, NewLabel("x"))
		r.FollowTextScale = true
		r.Handle(window.AppearanceEvent{TextScale: 1.25})
		if r.zoom() != 1.25 || r.windowRect().W != 320 {
			t.Fatalf("%s: following: zoom %v, width %v", how, r.zoom(), r.windowRect().W)
		}
		switch how {
		case "SetFollowSystem":
			r.SetFollowSystem(false)
		case "field+Frame":
			r.FollowSystem = false
			if err := r.Frame(); err != nil {
				t.Fatal(err)
			}
		case "field+event":
			r.FollowSystem = false
			r.Handle(window.AppearanceEvent{TextScale: 1.25})
		}
		if r.zoom() != 1 || r.Content().WidgetBase().Rect().W != 400 {
			t.Errorf("%s: off: zoom %v, content width %v; want 1 and 400", how, r.zoom(), r.Content().WidgetBase().Rect().W)
		}
		// On again: the desktop's latest text scale applies again.
		r.SetFollowSystem(true)
		if r.zoom() != 1.25 || r.Content().WidgetBase().Rect().W != 320 {
			t.Errorf("%s: on again: zoom %v, content width %v; want 1.25 and 320", how, r.zoom(), r.Content().WidgetBase().Rect().W)
		}
	}
}

// scrollProbe records the scroll deltas it is given.
type scrollProbe struct {
	Base
	got []gfx.Point
}

func (p *scrollProbe) Event(e Event) bool {
	if pe, ok := e.(*PointerEvent); ok && pe.Kind == PointerScroll {
		p.got = append(p.got, pe.Scroll)
		return true
	}
	return false
}

// A touchpad's pixel deltas are divided by the zoom, so content moves
// 1:1 under the fingers; wheel notches are passed on as they are.
func TestUIScalePreciseScroll(t *testing.T) {
	p := &scrollProbe{}
	r, _ := newTestRoot(t, 400, 300, p)
	r.SetUIScale(2)
	r.Handle(window.ScrollEvent{X: 100, Y: 100, DX: 10, DY: 30, Precise: true})
	r.Handle(window.ScrollEvent{X: 100, Y: 100, DY: 3})
	r.ResetZoom()
	r.Handle(window.ScrollEvent{X: 100, Y: 100, DY: 30, Precise: true})
	want := []gfx.Point{{X: 5, Y: 15}, {Y: 3}, {Y: 30}}
	if fmt.Sprint(p.got) != fmt.Sprint(want) {
		t.Errorf("scrolls %v, want %v", p.got, want)
	}
}

// Accessibility bounds, the input method's caret and the damage given
// to the host are in the host's pixels.
func TestUIScaleHostGeometry(t *testing.T) {
	f := NewTextField("hello")
	b := NewButton("OK", nil)
	ah := newAgedHost(400, 300, 1)
	r := NewRoot(&imeDamageHost{agedHost: ah}, testTheme(t, Light))
	r.SetContent(Column(b, f).WithPadding(Pad(10)))
	r.SetUIScale(1.5)
	f.Focus()
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	h := r.host.(*imeDamageHost)
	want := f.TextInputSpec()
	if got := h.spec; math.Abs(got.CaretX-want.CaretX*1.5) > 1e-9 || math.Abs(got.CaretY-want.CaretY*1.5) > 1e-9 ||
		math.Abs(got.CaretH-want.CaretH*1.5) > 1e-9 {
		t.Errorf("caret sent %v,%v h %v; want the field's %v,%v h %v times 1.5", got.CaretX, got.CaretY, got.CaretH, want.CaretX, want.CaretY, want.CaretH)
	}

	tree := r.AccessTree("Zoom")
	if wb := tree.Nodes[accessWindowID].Bounds; wb.W != 400 || wb.H != 300 {
		t.Errorf("window node %v, want 400x300", wb)
	}
	var bn, fn *a11y.Node
	for _, n := range tree.Nodes {
		switch n.Role {
		case a11y.RoleButton:
			bn = n
		case a11y.RoleTextField:
			fn = n
		}
	}
	if bn == nil || fn == nil {
		t.Fatal("no button or text field node")
	}
	if got, want := bn.Bounds, r.toHost(b.WindowRect()); got != want {
		t.Errorf("button bounds %v, want %v", got, want)
	}
	if fn.Text == nil || len(fn.Text.Lines) == 0 {
		t.Fatal("text field has no lines")
	}
	ln := fn.Text.Lines[0]
	if fr := r.toHost(f.WindowRect()); ln.Bounds.X < fr.X || ln.Bounds.X+ln.Bounds.W > fr.X+fr.W+1 {
		t.Errorf("line bounds %v outside the field's %v", ln.Bounds, fr)
	}
	// An incremental build scales only what it made, once.
	f.SetText("hello there")
	r.Frame()
	tree2 := r.AccessTree("Zoom")
	if got, want := tree2.Nodes[bn.ID].Bounds, r.toHost(b.WindowRect()); got != want {
		t.Errorf("button bounds after a change %v, want %v", got, want)
	}
	// A new zoom rebuilds the whole tree at the new scale.
	r.SetUIScale(2)
	tree3 := r.AccessTree("Zoom")
	if tree3.Changed != nil {
		t.Error("a zoom change gave an incremental tree")
	}
	if got, want := tree3.Nodes[bn.ID].Bounds, r.toHost(b.WindowRect()); got != want {
		t.Errorf("button bounds at 2 %v, want %v", got, want)
	}

	// Damage presented: a change to the button is presented in host
	// pixels, around the button's host rectangle.
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	h.damages = nil
	b.Invalidate()
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	hb := r.toHost(b.WindowRect())
	if len(h.damages) == 0 {
		t.Fatal("no damage presented")
	}
	d := h.damages[len(h.damages)-1]
	if d.W >= 400 && d.H >= 300 {
		t.Fatalf("damage %v: the whole window was presented", d)
	}
	if in := d.Intersect(hb); math.Abs(in.W-hb.W) > 1e-6 || math.Abs(in.H-hb.H) > 1e-6 {
		t.Errorf("damage %v does not cover the button's %v in host pixels", d, hb)
	}
}

// imeDamageHost is an aged host that takes text input and presents
// damage.
type imeDamageHost struct {
	*agedHost
	spec window.TextInputSpec
}

func (h *imeDamageHost) EnableTextInput(s window.TextInputSpec) { h.spec = s }
func (h *imeDamageHost) DisableTextInput()                      {}

// Native popups (menus) get sizes, anchors and margins in the host's
// pixels and paint at the popup's scale times the UI scale.
func TestUIScalePopups(t *testing.T) {
	r, _, _ := newPopupRoot(t)
	r.SetContent(NewLabel("content"))
	r.SetUIScale(2)
	r.Frame()
	items := []*MenuItem{{Label: "One"}, {Label: "Two"}}
	r.PopupMenuAt(items, gfx.Rect{X: 20, Y: 40, W: 30, H: 10}, window.PopupBelow, nil)
	r.Frame()
	if len(r.layers) != 1 || r.layers[0].win == nil {
		t.Fatal("menu has no popup")
	}
	l := r.layers[0]
	pop := l.win.(*popupHost)
	mr := l.Widget.WidgetBase().WindowRect()
	if mr.X != 20 || mr.Y != 50 {
		t.Errorf("menu at %v, want its top left at 20,50 under the anchor", mr)
	}
	m := 2 * popupMargin
	if pop.margin != m {
		t.Errorf("popup margin %d, want %d", pop.margin, m)
	}
	if pop.x != 40-m || pop.y != 100-m {
		t.Errorf("popup at %d,%d, want %d,%d", pop.x, pop.y, 40-m, 100-m)
	}
	if w := int(math.Ceil(mr.W * 2)); pop.w != w+2*m {
		t.Errorf("popup width %d, want %d", pop.w, w+2*m)
	}
	// The menu fills the popup: a pixel near its far corner is painted.
	if c := pop.fb.At(pop.w-m-6, pop.h-m-6); c == (gfx.Color{}) {
		t.Errorf("popup pixel near the menu's corner is clear: painted at the wrong scale")
	}
	// Zooming while it is open resizes it.
	r.SetUIScale(1)
	r.Frame()
	if w := int(math.Ceil(l.Widget.WidgetBase().WindowRect().W)); pop.w != w+2*pop.margin {
		t.Errorf("popup width %d after zooming back, want %d", pop.w, w+2*pop.margin)
	}
}

// Scrolling copies pixels at any UI scale on any host scale, and every
// frame matches a full repaint, also across a zoom change (#254's
// checks, at the scales the zoom gives).
func TestUIScaleScrollCopy(t *testing.T) {
	contents := []struct {
		name    string
		content func() (Widget, *scrollState, func())
		most    float64
	}{
		{"a button floating over the view", func() (Widget, *scrollState, func()) {
			sv := NewScrollView(Column(issue254Labels()...))
			fab := NewButton("FAB", nil)
			fab.AlignSelf = AlignEnd
			st := NewStack(sv, fab)
			st.Grow = 1
			return Column(st), &sv.s, nil
		}, 0.45},
		{"focus rings on every side of a list", func() (Widget, *scrollState, func()) {
			l := NewList(200, func(i int) string { return fmt.Sprint("row ", i) })
			l.Grow = 1
			left, right := NewTextArea(), NewButton("Right", nil)
			mid := Row(left, l, right)
			mid.Gap, mid.Grow = 0, 1
			below := NewTextField("below")
			col := Column(NewButton("Above", nil), mid, below)
			col.Gap = 0
			return col, &l.s, func() { below.Focus() }
		}, 0.7},
		{"nothing but the view", func() (Widget, *scrollState, func()) {
			sv := NewScrollView(Column(issue254Labels()...))
			sv.Grow = 1
			return Column(sv).WithPadding(Pad(40)), &sv.s, nil
		}, 0.2},
	}
	hostScales := []float64{1, 1.25, 1.5}
	zooms := []float64{1, 1.1, 1.25, 1.5}
	for ci, c := range contents {
		for hi, hs := range hostScales {
			for zi, z := range zooms {
				if smallRuns() && (ci+hi+zi)%2 != 0 {
					continue // half the combinations, each scale and zoom still covered
				}
				t.Run(fmt.Sprint(c.name, " at ", hs, "x", z), func(t *testing.T) {
					buffers := []int{1, 2}
					if smallRuns() {
						buffers = buffers[(ci+zi)/2%2:][:1] // one of the two
					}
					painted := uiScaleScrollRun(t, hs, z, c.content, buffers)
					t.Logf("the last scroll painted %.2f of the view", painted)
					if painted <= c.most {
						return
					}
					// A smaller window can share more of the view with
					// its neighbours (#254 then repaints it): what the
					// zoom gives must be what the same window would
					// give unzoomed.
					w, h := int(math.Round(uiScaleW/z)), int(math.Round(uiScaleH/z))
					want := issue254Run(t, w, h, hs*z, c.content, issue254Scrolls)
					if painted > want+0.02 {
						t.Errorf("the last scroll painted %.2f of the view, want at most %.2f (%.2f in a %dx%d window at scale %v)", painted, max(c.most, want), want, w, h, hs*z)
					}
				})
			}
		}
	}
}

// The window TestUIScaleScrollCopy scrolls in: whole logical pixels at
// every zoom it uses.
const uiScaleW, uiScaleH = 660, 495

// uiScaleScrollRun is issue254Run with a UI scale, a zoom change half
// way, and a clock that steps 0.6 s a frame, so a focused field's caret
// blinks between scrolls (its damage alone then repaints a frame whose
// buffer missed the last scroll).
func uiScaleScrollRun(t *testing.T, hostScale, zoom float64, content func() (Widget, *scrollState, func()), counts []int) (painted float64) {
	t.Helper()
	for _, buffers := range counts {
		ah := newAgedHost(uiScaleW, uiScaleH, buffers)
		ah.scale = hostScale
		r := NewRoot(copyHost{ah}, testTheme(t, Light))
		now := time.Unix(1000, 0)
		r.clock = func() time.Time { return now }
		r.SetUIScale(zoom)
		c, s, prep := content()
		r.SetContent(c)
		if prep != nil {
			prep()
		}
		frame := func(what string) {
			t.Helper()
			now = now.Add(600 * time.Millisecond)
			if err := r.Frame(); err != nil {
				t.Fatal(err)
			}
			want := gfx.NewSurface(ah.shown.W, ah.shown.H)
			r.Paint(want)
			if n, at := diffPixels(ah.shown, want); n > 0 {
				t.Fatalf("%d buffers, %s: %d pixels differ from a full repaint, first at %s (painted %v)", buffers, what, n, at, r.lastRects)
			}
		}
		for i := 0; i < 4; i++ {
			frame("start")
		}
		// A frame with only the caret's blink, after a scroll.
		blink := func(what string) {
			t.Helper()
			frame(what + ", then a blink")
		}
		scroll := func(i int, d gfx.Point) {
			before := s.off
			s.scrollBy(d, false)
			if s.off == before {
				t.Fatalf("scroll %d by %v did not move the view", i, d)
			}
			what := fmt.Sprint("scroll ", i, " by ", d, " at zoom ", r.zoom())
			frame(what)
			blink(what)
		}
		for i, d := range issue254Scrolls {
			scroll(i, d)
		}
		// Zoom away and back: offsets taken at one scale scroll at the
		// other, and the frames still match.
		r.ZoomIn()
		frame("zoomed in")
		scroll(100, gfx.Point{Y: 7})
		scroll(101, gfx.Point{Y: -30})
		r.SetUIScale(zoom)
		frame("zoomed back")
		for i, d := range issue254Scrolls {
			scroll(200+i, d)
		}
		view := s.owner.WindowRect()
		painted = r.lastRects.clip(view).area() / (view.W * view.H)
	}
	return painted
}

// A finger is hit-tested and pans in the Root's pixels: under zoom 2 a
// 100 host px pan over the left list moves it 50 (#318).
func TestTouchPanUnderZoom(t *testing.T) {
	mk := func() *ScrollView {
		col := Column()
		for i := 0; i < 100; i++ {
			col.Add(NewLabel("row"))
		}
		return NewScrollView(col)
	}
	a, b := mk(), mk()
	a.Grow, b.Grow = 1, 1
	r, _ := newTestRoot(t, 400, 400, Row(a, b).WithAlign(AlignStretch))
	r.SetUIScale(2)
	r.Layout()
	// host x=150 is root x=75: over a (root 0..96), not b (root 104..200)
	fg := &fingers{r: r}
	fg.down_(1, 150, 180)
	for d := 10.0; d <= 100; d += 10 {
		fg.move(1, 150, 180-d)
	}
	fg.up(1, 150, 80)
	if a.s.off.Y != 50 || b.s.off.Y != 0 {
		t.Errorf("a finger over the left list moved 100 host px: a=%v b=%v, want a=50 b=0", a.s.off.Y, b.s.off.Y)
	}
	// One finger in the lower right, outside the Root's pixels unless
	// converted, still pans the right list.
	fg.down_(1, 300, 300)
	for d := 10.0; d <= 40; d += 10 {
		fg.move(1, 300, 300-d)
	}
	fg.up(1, 300, 260)
	if b.s.off.Y != 20 {
		t.Errorf("a 40 host px pan in the lower right: b=%v, want 20", b.s.off.Y)
	}
}

// gestureProbe records the GestureEvents it gets.
type gestureProbe struct {
	Base
	got []GestureEvent
}

func (p *gestureProbe) Event(e Event) bool {
	if ge, ok := e.(*GestureEvent); ok {
		p.got = append(p.got, *ge)
		return true
	}
	return false
}

// Touchpad gesture positions are in the Root's pixels and their deltas
// are divided by the zoom, as for precise scrolling (#318).
func TestUIScaleTouchpadGesture(t *testing.T) {
	p := &gestureProbe{}
	r, _ := newTestRoot(t, 400, 300, p)
	r.SetUIScale(2)
	r.Layout()
	r.Handle(window.GestureEvent{Kind: window.GesturePinchBegin, X: 300, Y: 200, Scale: 1})
	r.Handle(window.GestureEvent{Kind: window.GesturePinchUpdate, X: 300, Y: 200, Scale: 1.5, DX: 10, DY: -20})
	r.Handle(window.GestureEvent{Kind: window.GesturePinchEnd, X: 300, Y: 200, Scale: 1.5})
	if len(p.got) != 3 {
		t.Fatalf("got %d gesture events, want 3", len(p.got))
	}
	if p.got[0].Pos != (gfx.Point{X: 150, Y: 100}) {
		t.Errorf("pinch at %v, want (150,100)", p.got[0].Pos)
	}
	if d := p.got[1].Delta; d != (gfx.Point{X: 5, Y: -10}) {
		t.Errorf("pinch moved %v, want (5,-10)", d)
	}
}
