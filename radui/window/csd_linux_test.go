//go:build linux

package window

import (
	"image/png"
	"os"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/platform/wayland"
)

func testCSDWindow() *wlWindow {
	w := &Window{width: 300, height: 200, scale: 1, title: "radui-go demo"}
	return &wlWindow{w: w, b: &wlBackend{}, csd: true, activated: true}
}

func TestCSDHit(t *testing.T) {
	ww := testCSDWindow()
	m, tt := float64(decoMargin), float64(decoTitle)
	for _, c := range []struct {
		x, y  float64
		part  decoPart
		edges uint32
	}{
		{m + 10, m + tt + 10, partContent, 0},
		{m + 10, m + 5, partTitle, 0},
		{m + 300 - 5, m + 5, partClose, 0},
		{m + 300 - decoButton - 5, m + 5, partMaximize, 0},
		{m + 300 - 2*decoButton - 5, m + 5, partMinimize, 0},
		{2, m + 100, partEdge, wayland.EdgeLeft},
		{m + 150, 2, partEdge, wayland.EdgeTop},
		{2, 2, partEdge, wayland.EdgeTopLeft},
		{m + 300 + 3, m + tt + 200 + 3, partEdge, wayland.EdgeBottomRight},
	} {
		p, e := ww.hit(c.x, c.y)
		if p != c.part || e != c.edges {
			t.Errorf("hit(%v,%v) = %d %d, want %d %d", c.x, c.y, p, e, c.part, c.edges)
		}
	}
	ww.maximized = true
	if ww.marginW() != 0 {
		t.Error("maximized window keeps a margin")
	}
	if p, _ := ww.hit(10, decoTitle+10); p != partContent {
		t.Error("maximized content hit")
	}
	ww.fullscreen = true
	if ww.titleH() != 0 {
		t.Error("fullscreen window keeps a title bar")
	}
}

func TestCSDDraw(t *testing.T) {
	ww := testCSDWindow()
	ww.hover = partClose
	fw, fh, m, tp := ww.layout()
	s := gfx.NewSurface(fw+2*m, fh+tp+2*m)
	s.Clear(gfx.RGB(255, 0, 255)) // stale pixels
	content := gfx.NewSurfaceFrom(s.Pix[(m+tp)*s.Stride+m*4:], fw, fh, s.Stride)
	content.Clear(gfx.RGB(10, 120, 200))
	ww.drawDecorations(s)
	if c := s.Pixel(m+fw/2, m+tp+fh/2); c != gfx.RGB(10, 120, 200) {
		t.Errorf("decorations touched the content: %v", c)
	}
	if c := s.Pixel(0, 0); c.A > 10 {
		t.Errorf("corner should be (nearly) transparent shadow: %v", c)
	}
	if c := s.Pixel(m+fw-decoButton/2, m+3); c != gfx.RGB(196, 43, 28) {
		t.Errorf("hovered close button = %v", c)
	}
	if ww.b.deco.face != nil {
		// Title ink: light pixels in the bar, clear of the buttons.
		ink := 0
		for y := m; y < m+tp-1; y++ {
			for x := m; x < m+fw-3*decoButton; x++ {
				if s.Pixel(x, y).R > 150 {
					ink++
				}
			}
		}
		if ink < 20 {
			t.Errorf("title not drawn (%d light pixels)", ink)
		}
	} else {
		t.Log("no system font; title not drawn")
	}
	if out := os.Getenv("CSD_PNG"); out != "" {
		f, _ := os.Create(out)
		png.Encode(f, s)
		f.Close()
	}
}

// A long title at scale 2 is truncated short of the buttons.
func TestCSDLongTitle(t *testing.T) {
	ww := testCSDWindow()
	ww.w.scale = 2
	ww.w.title = "An extremely long window title that cannot possibly fit in three hundred pixels"
	fw, fh, m, tp := ww.layout()
	s := gfx.NewSurface(fw+2*m, fh+tp+2*m)
	ww.drawDecorations(s)
	if ww.b.deco.face == nil {
		t.Skip("no system font")
	}
	// Nothing light between the title area and the minimize button.
	bx := m + fw - 3*decoButton*2
	for y := m; y < m+tp-2; y++ {
		for x := bx - 2*10; x < bx; x++ {
			if s.Pixel(x, y).R > 120 {
				t.Fatalf("title ink at %d,%d next to the buttons", x, y)
			}
		}
	}
	if out := os.Getenv("CSD_PNG2"); out != "" {
		f, _ := os.Create(out)
		png.Encode(f, s)
		f.Close()
	}
}

// A drag that starts over the content and ends outside it (over the title
// bar, the border, or off the window altogether) still delivers its moves
// and its release to the app.
func TestDragLeavesContent(t *testing.T) {
	for _, csd := range []bool{true, false} {
		app := &App{}
		w := &Window{width: 300, height: 200, scale: 1}
		ww := &wlWindow{w: w, b: &wlBackend{app: app}, csd: csd}
		b := ww.b
		move := func(x, y float64) { b.ptrX, b.ptrY = x, y; ww.pointerMoved() }
		ox, oy := float64(ww.marginW()), float64(ww.marginW()+ww.titleH())

		move(ox+50, oy+50)
		ww.pointerButton(1, wayland.BtnLeft, true)
		move(ox+50, oy-5) // the title bar, or above the window
		move(-40, -40)    // well outside
		ww.pointerButton(2, wayland.BtnLeft, false)

		var kinds []string
		for _, e := range app.queue {
			switch e := e.(type) {
			case PointerEvent:
				kinds = append(kinds, map[PointerKind]string{PointerEnter: "enter", PointerMove: "move", PointerLeave: "leave"}[e.Kind])
			case ButtonEvent:
				if e.Pressed {
					kinds = append(kinds, "down")
				} else {
					kinds = append(kinds, "up")
					if e.X != -40-ox || e.Y != -40-oy {
						t.Errorf("csd=%v: release at %v,%v", csd, e.X, e.Y)
					}
				}
			default:
				kinds = append(kinds, "other")
			}
		}
		want := []string{"enter", "down", "move", "move", "up", "leave"}
		if len(kinds) != len(want) {
			t.Fatalf("csd=%v: events %v, want %v", csd, kinds, want)
		}
		for i := range want {
			if kinds[i] != want[i] {
				t.Fatalf("csd=%v: events %v, want %v", csd, kinds, want)
			}
		}
		if ww.inContent || ww.grab != 0 {
			t.Errorf("csd=%v: still in content after the drag", csd)
		}

		// A press on the title bar is not the app's, nor is its release.
		if csd {
			app.queue = nil
			move(ox+50, oy-5)
			ww.press = partNone
			ww.pointerButton(3, wayland.BtnMiddle, true)
			ww.pointerButton(4, wayland.BtnMiddle, false)
			if len(app.queue) != 0 {
				t.Errorf("title bar click reached the app: %v", app.queue)
			}
		}
	}
}

// When the compositor cancels a drag with wl_pointer.leave while buttons
// are still down, the app gets a release for each press, then the leave.
func TestLeaveDuringDragReleases(t *testing.T) {
	for _, csd := range []bool{true, false} {
		app := &App{}
		w := &Window{width: 300, height: 200, scale: 1}
		ww := &wlWindow{w: w, b: &wlBackend{app: app}, csd: csd}
		b := ww.b
		ox, oy := float64(ww.marginW()), float64(ww.marginW()+ww.titleH())
		b.ptrX, b.ptrY = ox+20, oy+20
		ww.pointerMoved()
		ww.pointerButton(1, wayland.BtnLeft, true)
		ww.pointerButton(2, wayland.BtnRight, true)
		ww.pointerButton(3, wayland.BtnRight, false)
		app.queue = nil
		ww.pointerLeft()
		var got []string
		for _, e := range app.queue {
			switch e := e.(type) {
			case ButtonEvent:
				if e.Pressed || e.Button != ButtonLeft {
					t.Errorf("csd=%v: unexpected %+v", csd, e)
				}
				got = append(got, "up")
			case PointerEvent:
				if e.Kind == PointerLeave {
					got = append(got, "leave")
				}
			}
		}
		if len(got) != 2 || got[0] != "up" || got[1] != "leave" {
			t.Errorf("csd=%v: events %v, want [up leave]", csd, got)
		}
		if ww.grab != 0 || len(ww.held) != 0 {
			t.Errorf("csd=%v: grab not cleared", csd)
		}
	}
}

func TestTrackKey(t *testing.T) {
	b := &wlBackend{}
	if b.trackKey(30, false) {
		t.Error("release of a key pressed elsewhere reached the app")
	}
	if !b.trackKey(30, true) || !b.trackKey(30, true) || len(b.keysDown) != 1 {
		t.Error("press not tracked once")
	}
	if !b.trackKey(30, false) || len(b.keysDown) != 0 {
		t.Error("release not tracked")
	}
}

// At fractional scales the buffer is the whole surface times the scale,
// rounded once, so it matches the viewport's destination and the
// compositor need not resample it; the content still fits inside.
func TestCSDBufferFractional(t *testing.T) {
	for _, s := range []float64{1, 1.25, 1.5, 1.75, 2, 2.25} {
		for _, size := range [][2]int{{300, 200}, {801, 601}, {803, 599}, {1001, 777}} {
			for _, maxed := range []bool{false, true} {
				ww := testCSDWindow()
				ww.w.scale, ww.w.width, ww.w.height, ww.maximized = s, size[0], size[1], maxed
				fw, fh, m, tp, bw, bh := ww.bufferLayout()
				lm, lt := ww.marginW(), ww.titleH()
				ww0, wh0 := scaled(size[0]+2*lm, s), scaled(size[1]+lt+2*lm, s)
				if bw != ww0 || bh != wh0 {
					t.Errorf("scale %v size %v maximized %v: buffer %dx%d, want %dx%d", s, size, maxed, bw, bh, ww0, wh0)
				}
				if m < 0 || tp < 0 || m+fw > bw || m+tp+fh > bh {
					t.Errorf("scale %v size %v maximized %v: content %dx%d at (%d,%d) outside %dx%d", s, size, maxed, fw, fh, m, m+tp, bw, bh)
				}
				if fw2, fh2 := ww.w.FramebufferSize(); fw != fw2 || fh != fh2 {
					t.Errorf("content %dx%d, framebuffer %dx%d", fw, fh, fw2, fh2)
				}
			}
		}
	}
}

// A new title is drawn by RadUI there, so it needs a frame.
func TestCSDTitleNeedsFrame(t *testing.T) {
	ww := testCSDWindow()
	ww.setTitle("new")
	if !ww.w.needsFrame {
		t.Error("no frame for a new title")
	}
}

// The close button's highlight needs a frame, also when the pointer's
// events come with it (#288).
func TestCSDNeedsFrame(t *testing.T) {
	a, _ := newFakeApp()
	w, err := a.NewWindow(Options{Width: 300, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	ww := &wlWindow{w: w, b: &wlBackend{app: a}, csd: true}
	ww.b.ptrX, ww.b.ptrY = decoMargin+280, decoMargin+decoTitle+10
	ww.pointerMoved()
	for range a.PollTimeout(0) {
	}
	if w.NeedsFrame() {
		t.Error("needs a frame with the pointer over the content")
	}
	ww.b.ptrY = decoMargin + 10
	ww.pointerMoved()
	n := 0
	for range a.PollTimeout(0) {
		n++
	}
	if n == 0 || !w.NeedsFrame() {
		t.Errorf("%d events, NeedsFrame %v", n, w.NeedsFrame())
	}
	w.Present()
	if w.NeedsFrame() {
		t.Error("needs a frame after Present")
	}
}

func TestContentType(t *testing.T) {
	for _, c := range []struct {
		sp            TextInputSpec
		hint, purpose uint32
	}{
		{TextInputSpec{}, 0, 0},
		{TextInputSpec{Multiline: true, Terminal: true}, 0x200, 13},
		{TextInputSpec{Terminal: true, Password: true}, 0xc0, 8},
	} {
		if h, p := contentType(&c.sp); h != c.hint || p != c.purpose {
			t.Errorf("%+v: hint %#x purpose %d", c.sp, h, p)
		}
	}
}

// The title bar and the shadow end inside a pixel at many scales; the
// content's pixels stay as they are.
func TestCSDContentUntouched(t *testing.T) {
	for _, scale := range []float64{1, 1.1, 1.25, 1.3, 1.5, 1.7, 2} {
		for _, maximized := range []bool{false, true} {
			ww := testCSDWindow()
			ww.w.scale, ww.maximized = scale, maximized
			ww.hover, ww.press = partClose, partClose
			fw, fh, m, tp := ww.layout()
			s := gfx.NewSurface(fw+2*m, fh+tp+2*m)
			content := gfx.NewSurfaceFrom(s.Pix[(m+tp)*s.Stride+m*4:], fw, fh, s.Stride)
			want := gfx.RGB(10, 120, 200)
			content.Clear(want)
			ww.drawDecorations(s)
			bad := 0
			for y := range fh {
				for x := range fw {
					if content.Pixel(x, y) != want {
						bad++
					}
				}
			}
			if bad > 0 {
				t.Errorf("scale %v, maximized %v: %d pixels of the content changed", scale, maximized, bad)
			}
		}
	}
}

// A maximized window has no pixel that the desktop shows through, at any
// scale that wp_fractional_scale_v1 can name from 100 % to 300 % (#353).
func TestCSDMaximizedOpaque(t *testing.T) {
	ww := testCSDWindow()
	ww.maximized = true
	for s120 := 120; s120 <= 360; s120++ {
		s := float64(s120) / 120
		ww.w.scale = s
		for n := 1; n <= 2600; n++ {
			ww.w.width, ww.w.height = n, n
			fw, fh, m, tp, bw, bh := ww.bufferLayout()
			if m != 0 || fw != bw || tp+fh != bh || bh > max(scaled(n+decoTitle, s), fh) || tp < scaled(decoTitle, s)-1 || tp > scaled(decoTitle, s)+1 {
				t.Fatalf("scale %d/120, side %d: content %dx%d after a bar of %d in %dx%d", s120, n, fw, fh, tp, bw, bh)
			}
		}
		for n := 126; n < 136; n++ { // with every fraction of a pixel at the edges
			ww.w.width, ww.w.height = n, n-120
			_, _, _, tp, bw, bh := ww.bufferLayout()
			d := gfx.NewSurface(bw, bh)
			ww.drawDecorations(d)
			for y := range tp {
				for x := range bw {
					if c := d.Pixel(x, y); c.A != 255 {
						t.Fatalf("scale %d/120, %dx%d: %v at %d,%d of a bar of %dx%d", s120, n, n-120, c, x, y, bw, tp)
					}
				}
			}
		}
	}
}
