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
	w := &Window{width: 300, height: 200, scale: 1}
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
	if out := os.Getenv("CSD_PNG"); out != "" {
		f, _ := os.Create(out)
		png.Encode(f, s)
		f.Close()
	}
}
