package window

import (
	"image"
	"image/color"
	"testing"
)

func TestNewCursorChecks(t *testing.T) {
	a, _ := newFakeApp()
	w, err := a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		img  image.Image
		hot  image.Point
	}{
		{"nil", nil, image.Point{}},
		{"empty", image.NewNRGBA(image.Rect(0, 0, 0, 4)), image.Point{}},
		{"too wide", image.NewNRGBA(image.Rect(0, 0, 257, 4)), image.Point{}},
		{"hot left", image.NewNRGBA(image.Rect(0, 0, 8, 8)), image.Pt(-1, 0)},
		{"hot below", image.NewNRGBA(image.Rect(0, 0, 8, 8)), image.Pt(0, 8)},
	} {
		if _, err := a.NewCursor(tc.img, tc.hot); err == nil {
			t.Errorf("%s: no error", tc.name)
		}
	}
	// The image is copied, from its own origin.
	src := image.NewNRGBA(image.Rect(5, 5, 9, 8))
	src.SetNRGBA(5, 5, color.NRGBA{1, 2, 3, 4})
	c, err := a.NewCursor(src, image.Pt(3, 2))
	if err != nil {
		t.Fatal(err)
	}
	if c < cursorCustomFirst || !c.isCustom() {
		t.Fatalf("custom cursor %d", c)
	}
	src.SetNRGBA(5, 5, color.NRGBA{})
	ci, ok := a.customCursor(c)
	if !ok || ci.img.Rect != image.Rect(0, 0, 4, 3) || ci.img.NRGBAAt(0, 0) != (color.NRGBA{1, 2, 3, 4}) || ci.hot != image.Pt(3, 2) {
		t.Errorf("stored cursor %+v", ci)
	}
	w.SetCursor(c)
	a.ReleaseCursor(c)
	if w.cursor != CursorDefault {
		t.Errorf("window cursor %d after ReleaseCursor, want CursorDefault", w.cursor)
	}
	if _, ok := a.customCursor(c); ok {
		t.Error("released cursor still kept")
	}
	a.ReleaseCursor(CursorText) // ignored
	// 127 at a time; a released value is handed out again.
	img := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	var cs []Cursor
	for {
		c, err := a.NewCursor(img, image.Point{})
		if err != nil {
			break
		}
		cs = append(cs, c)
	}
	// Round-robin: c (128) was released, so the values go on from 129
	// and come back to 128 last.
	if len(cs) != 127 || cs[0] != c+1 || cs[len(cs)-2] != 254 || cs[len(cs)-1] != c {
		t.Fatalf("%d cursors, first %d, last %d; want 127, 129 to 254 then 128", len(cs), cs[0], cs[len(cs)-1])
	}
	a.ReleaseCursor(cs[10])
	if c, err := a.NewCursor(img, image.Point{}); err != nil || c != cs[10] {
		t.Errorf("after a release: %d, %v; want %d", c, err, cs[10])
	}
	a.Close()
	if _, err := a.NewCursor(img, image.Point{}); err == nil {
		t.Error("NewCursor after Close: no error")
	}
}

// A cursor made right after one is released gets a new value, so a
// holder that caches the last cursor it set (widget.Root) sets it.
func TestNewCursorRoundRobin(t *testing.T) {
	a, _ := newFakeApp()
	img := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	c1, err := a.NewCursor(img, image.Point{})
	if err != nil {
		t.Fatal(err)
	}
	a.ReleaseCursor(c1)
	c2, err := a.NewCursor(img, image.Point{})
	if err != nil || c2 == c1 {
		t.Errorf("after releasing %d: %d, %v; want another value", c1, c2, err)
	}
}

func TestScaledCursor(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	img.SetNRGBA(2, 1, color.NRGBA{9, 9, 9, 9})
	ci := &cursorImage{img, image.Pt(2, 1)}
	if out, hot := scaledCursor(ci, 1); out != img || hot != ci.hot {
		t.Error("scale 1 copies")
	}
	out, hot := scaledCursor(ci, 2)
	if out.Rect != image.Rect(0, 0, 6, 4) || hot != image.Pt(4, 2) {
		t.Fatalf("scale 2: %v hot %v", out.Rect, hot)
	}
	for _, p := range []image.Point{{4, 2}, {5, 2}, {4, 3}, {5, 3}} {
		if out.NRGBAAt(p.X, p.Y) != (color.NRGBA{9, 9, 9, 9}) {
			t.Errorf("scale 2: pixel %v not from 2,1", p)
		}
	}
	if out.NRGBAAt(3, 2).A != 0 {
		t.Error("scale 2: pixel 3,2 not from 1,1")
	}
	if out, hot := scaledCursor(ci, 1.5); out.Rect != image.Rect(0, 0, 5, 3) || hot != image.Pt(3, 1) {
		t.Errorf("scale 1.5: %v hot %v", out.Rect, hot)
	}
}

func TestLockPointerWithoutSupport(t *testing.T) {
	a, _ := newFakeApp()
	w, _ := a.NewWindow(Options{})
	if w.LockPointer() || w.PointerLocked() {
		t.Error("a backend without pointer lock locks")
	}
	w.UnlockPointer() // no panic
	w.Close()
	if w.LockPointer() {
		t.Error("a closed window locks")
	}
}
