//go:build linux

package window

import (
	"image/png"
	"os"
	"testing"

	"git.radon.win/radon/radui-go/gfx"
	"git.radon.win/radon/radui-go/platform/wayland"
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
