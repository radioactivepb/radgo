//go:build linux

package window

import (
	"encoding/binary"
	"image"
	"os"
	"path/filepath"
	"testing"

	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// themeCursorImage is one picture of a test cursor file.
type themeCursorImage struct{ size, w, h, hx, hy int }

// themeCursorWrite writes an XCursor file of white pictures.
func themeCursorWrite(t *testing.T, dir, theme, name string, imgs ...themeCursorImage) {
	t.Helper()
	const chunk = 0xfffd0002 // an image
	b := []byte("Xcur")
	put := func(vs ...uint32) {
		for _, v := range vs {
			b = binary.LittleEndian.AppendUint32(b, v)
		}
	}
	put(16, 0x10000, uint32(len(imgs)))
	pos := 16 + 12*len(imgs)
	for _, im := range imgs {
		put(chunk, uint32(im.size), uint32(pos))
		pos += 36 + 4*im.w*im.h
	}
	for _, im := range imgs {
		put(36, chunk, uint32(im.size), 1, uint32(im.w), uint32(im.h), uint32(im.hx), uint32(im.hy), 50)
		for range im.w * im.h {
			put(0xffffffff)
		}
	}
	p := filepath.Join(dir, theme, "cursors")
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p, name), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// themeCursorShown is what the pointer shows after the latest set_cursor:
// the picture's size and buffer scale, and the hot spot as sent.
type themeCursorShown struct {
	w, h, scale int
	hot         image.Point
}

func themeCursorLast(s *wlFake) themeCursorShown {
	surfs, hots := pointerLockWlCursors(s)
	if len(surfs) == 0 {
		return themeCursorShown{}
	}
	surf, out := surfs[len(surfs)-1], themeCursorShown{scale: 1, hot: hots[len(hots)-1]}
	var buf uint32
	for _, r := range s.requests("wl_surface") {
		switch {
		case r.id == surf && r.op == 1: // attach
			buf = wle.Uint32(r.args)
		case r.id == surf && r.op == 8: // set_buffer_scale
			out.scale = int(wle.Uint32(r.args))
		}
	}
	for _, r := range s.requests("wl_shm_pool") {
		if r.op == 0 && wle.Uint32(r.args) == buf { // create_buffer
			out.w, out.h = int(wle.Uint32(r.args[8:])), int(wle.Uint32(r.args[12:]))
		}
	}
	return out
}

// themeCursorSet sets c and returns what the pointer then shows.
func themeCursorSet(t *testing.T, s *wlFake, a *App, w *Window, c Cursor) themeCursorShown {
	t.Helper()
	n := showHideCount(s, "wl_pointer", 0)
	w.SetCursor(c)
	wlPump(t, a, "set_cursor", func() bool { return showHideCount(s, "wl_pointer", 0) > n })
	return themeCursorLast(s)
}

// themeCursorSetup is a window with the pointer in it, on a compositor
// without cursor-shape-v1, and the theme "t" in dir as the user's.
func themeCursorSetup(t *testing.T, dir string) (*wlFake, *pointerLockWlFake, *App, *Window) {
	t.Setenv("XCURSOR_PATH", dir)
	t.Setenv("XCURSOR_THEME", "t")
	t.Setenv("XCURSOR_SIZE", "24")
	s, f, a, w := pointerLockWlSetup(t, false)
	ww := w.be.(*wlWindow)
	pointerLockWlEnter(s, f, w, 7, 40, 30)
	wlPump(t, a, "enter", func() bool {
		return ww.b.ptrFocus == ww && showHideCount(s, "wl_pointer", 0) > 0
	})
	return s, f, a, w
}

// The arrow drawn when the theme has nothing.
var themeCursorArrow = themeCursorShown{24, 24, 1, image.Pt(1, 1)}

func TestWaylandFakeThemeCursor(t *testing.T) {
	dir := t.TempDir()
	at := func(size, hx, hy int) themeCursorImage { return themeCursorImage{size, size, size, hx, hy} }
	themeCursorWrite(t, dir, "t", "default", at(24, 2, 3), at(48, 8, 10))
	themeCursorWrite(t, dir, "t", "xterm", at(24, 12, 11))          // an old name for text
	themeCursorWrite(t, dir, "t", "pointer", at(24, 9, 4))          // grab's fallback
	themeCursorWrite(t, dir, "t", "crosshair", at(24, 12, 12))      // no large one
	themeCursorWrite(t, dir, "default", "col-resize", at(24, 5, 6)) // only the default theme
	themeCursorWrite(t, dir, "t", "move", themeCursorImage{48, 47, 45, 46, 44})
	// An animation: two pictures of one size.
	themeCursorWrite(t, dir, "t", "wait", at(24, 7, 7), themeCursorImage{24, 30, 30, 1, 2})
	if err := os.WriteFile(filepath.Join(dir, "t", "cursors", "help"), []byte("not a cursor"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, _, a, w := themeCursorSetup(t, dir)
	ww := w.be.(*wlWindow)

	deflt := themeCursorShown{24, 24, 1, image.Pt(2, 3)}
	if got := themeCursorLast(s); got != deflt {
		t.Errorf("on enter: %+v, want the theme's arrow %+v", got, deflt)
	}
	for _, tc := range []struct {
		name string
		c    Cursor
		want themeCursorShown
	}{
		{"text by its X name", CursorText, themeCursorShown{24, 24, 1, image.Pt(12, 11)}},
		{"pointer", CursorPointer, themeCursorShown{24, 24, 1, image.Pt(9, 4)}},
		{"grab, by its fallback", CursorGrab, themeCursorShown{24, 24, 1, image.Pt(9, 4)}},
		{"from the default theme", CursorResizeCol, themeCursorShown{24, 24, 1, image.Pt(5, 6)}},
		{"nowhere: the arrow", CursorZoomIn, deflt},
		{"a broken file: the arrow", CursorHelp, deflt},
		{"an animation's first picture", CursorWait, themeCursorShown{24, 24, 1, image.Pt(7, 7)}},
		{"a shape no window has", 100, deflt},
	} {
		if got := themeCursorSet(t, s, a, w, tc.c); got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
	w.SetCursor(CursorHidden)
	wlPump(t, a, "hidden", func() bool {
		surfs, _ := pointerLockWlCursors(s)
		return surfs[len(surfs)-1] == 0
	})
	if got := themeCursorSet(t, s, a, w, CursorText); got.hot != image.Pt(12, 11) {
		t.Errorf("after hiding: %+v", got)
	}

	// At scale 2 the larger picture, its hot spot in surface units; a
	// theme without it keeps the cursor's size on screen.
	themeCursorSet(t, s, a, w, CursorDefault)
	n := showHideCount(s, "wl_pointer", 0)
	ww.preferredScale = 2
	ww.updateScale()
	wlPump(t, a, "new scale", func() bool { return showHideCount(s, "wl_pointer", 0) > n })
	if got, want := themeCursorLast(s), (themeCursorShown{48, 48, 2, image.Pt(4, 5)}); got != want {
		t.Errorf("default at scale 2: %+v, want %+v", got, want)
	}
	if got, want := themeCursorSet(t, s, a, w, CursorCrosshair), (themeCursorShown{24, 24, 1, image.Pt(12, 12)}); got != want {
		t.Errorf("only a small picture: %+v, want %+v", got, want)
	}
	if got, want := themeCursorSet(t, s, a, w, CursorMove), (themeCursorShown{48, 46, 2, image.Pt(23, 22)}); got != want {
		t.Errorf("odd sides: %+v, want %+v padded", got, want)
	}
	if err := a.Err(); err != nil {
		t.Fatal(err)
	}

	// Close frees every picture.
	live := 0
	for _, cc := range ww.b.themed.images {
		if cc != nil {
			live++
		}
	}
	b := ww.b
	b.closeThemeCursor()
	if live == 0 || b.themed.surf != nil || len(b.themed.images) != 0 {
		t.Errorf("after close: %d pictures were kept, state %+v", live, b.themed)
	}
	wlPump(t, a, "buffers destroyed", func() bool { return showHideCount(s, "wl_buffer", 0) >= live })
}

// Each shape is read once, also when there is nothing to read.
func TestWaylandFakeThemeCursorReadOnce(t *testing.T) {
	dir := t.TempDir()
	themeCursorWrite(t, dir, "t", "default", themeCursorImage{24, 24, 24, 2, 3})
	themeCursorWrite(t, dir, "t", "text", themeCursorImage{24, 24, 24, 12, 11})
	s, _, a, w := themeCursorSetup(t, dir)
	text := themeCursorSet(t, s, a, w, CursorText)
	missing := themeCursorSet(t, s, a, w, CursorPointer)
	if err := os.Remove(filepath.Join(dir, "t", "cursors", "text")); err != nil {
		t.Fatal(err)
	}
	themeCursorWrite(t, dir, "t", "pointer", themeCursorImage{24, 24, 24, 9, 4})
	if got := themeCursorSet(t, s, a, w, CursorText); got != text {
		t.Errorf("text again: %+v, want %+v from memory", got, text)
	}
	if got := themeCursorSet(t, s, a, w, CursorPointer); got != missing {
		t.Errorf("pointer again: %+v, want %+v as before", got, missing)
	}
}

func TestWaylandFakeThemeCursorNone(t *testing.T) {
	s, _, a, w := themeCursorSetup(t, t.TempDir())
	for _, c := range []Cursor{CursorDefault, CursorText, CursorResizeSW} {
		if got := themeCursorSet(t, s, a, w, c); got != themeCursorArrow {
			t.Errorf("cursor %d with no theme: %+v, want the drawn arrow", c, got)
		}
	}
}

// The resize edges of the window's own decorations use the theme too.
func TestWaylandFakeThemeCursorTitleBarEdge(t *testing.T) {
	dir := t.TempDir()
	themeCursorWrite(t, dir, "t", "sb_h_double_arrow", themeCursorImage{24, 24, 24, 11, 13})
	s, f, a, w := themeCursorSetup(t, dir)
	ww := w.be.(*wlWindow)
	if !ww.csd {
		t.Skip("no client-side decorations")
	}
	n := showHideCount(s, "wl_pointer", 0)
	// Just left of the content.
	pointerLockWlEnter(s, f, w, 9, -2, 100)
	wlPump(t, a, "edge", func() bool { return showHideCount(s, "wl_pointer", 0) > n })
	if got, want := themeCursorLast(s), (themeCursorShown{24, 24, 1, image.Pt(11, 13)}); got != want {
		t.Errorf("on the left edge: %+v, want %+v", got, want)
	}
}

// With cursor-shape-v1 every shape is asked for by its number there.
func TestWaylandFakeCursorShapes(t *testing.T) {
	want := map[string]uint32{}
	for i, n := range []string{"default", "context-menu", "help", "pointer", "progress", "wait", "cell",
		"crosshair", "text", "vertical-text", "alias", "copy", "move", "no-drop", "not-allowed", "grab",
		"grabbing", "e-resize", "n-resize", "ne-resize", "nw-resize", "s-resize", "se-resize", "sw-resize",
		"w-resize", "ew-resize", "ns-resize", "nesw-resize", "nwse-resize", "col-resize", "row-resize",
		"all-scroll", "zoom-in", "zoom-out"} {
		want[n] = uint32(i + 1) // cursor-shape-v1 numbers them from 1, in this order
	}
	if len(cursorShapes) != len(cursorTable) {
		t.Fatalf("%d shapes for %d cursors", len(cursorShapes), len(cursorTable))
	}
	for i, v := range cursorShapes {
		if c := Cursor(i); c != CursorHidden && v != want[cursorTable[c].css] {
			t.Errorf("cursor %q: shape %d, want %d", cursorTable[c].css, v, want[cursorTable[c].css])
		}
	}
	if wayland.CursorZoomOut != 34 {
		t.Error("cursor-shape numbers changed")
	}
}
