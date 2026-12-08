package widget

import (
	"image/png"
	"os"
	"sync"
	"testing"

	"git.radon.win/radon/radui-go/gfx"
	"git.radon.win/radon/radui-go/text"
	"git.radon.win/radon/radui-go/window"
)

// testHost is an offscreen Host.
type testHost struct {
	w, h     int
	scale    float64
	fb       *gfx.Surface
	presents int
	cursor   window.Cursor
	clip     string
}

func newTestHost(w, h int) *testHost { return &testHost{w: w, h: h, scale: 1} }

func (h *testHost) Size() (int, int)          { return h.w, h.h }
func (h *testHost) Scale() float64            { return h.scale }
func (h *testHost) FramePending() bool        { return false }
func (h *testHost) Present() error            { h.presents++; return nil }
func (h *testHost) SetCursor(c window.Cursor) { h.cursor = c }
func (h *testHost) Framebuffer() *gfx.Surface {
	fw, fh := int(float64(h.w)*h.scale+0.5), int(float64(h.h)*h.scale+0.5)
	if h.fb == nil || h.fb.W != fw || h.fb.H != fh {
		h.fb = gfx.NewSurface(fw, fh)
	}
	h.fb.ResetState()
	return h.fb
}

var (
	themeOnce  sync.Once
	themeFonts [5][]*text.Font
	themeErr   error
)

func testTheme(t testing.TB, s Scheme) *Theme {
	themeOnce.Do(func() {
		cat := text.ScanFonts()
		var err error
		if themeFonts[0], err = cat.UI(400); err != nil {
			themeErr = err
			return
		}
		themeFonts[1], _ = cat.UI(700)
		themeFonts[2], _ = cat.Monospace(400)
		themeFonts[3], _ = cat.UIItalic(400)
		themeFonts[4], _ = cat.UIItalic(700)
	})
	if themeErr != nil {
		t.Skip("no fonts:", themeErr)
	}
	return NewThemeFonts(s, themeFonts[0], themeFonts[1], themeFonts[2]).
		WithFonts(Italic, themeFonts[3]).WithFonts(BoldItalic, themeFonts[4])
}

func newTestRoot(t testing.TB, w, h int, content Widget) (*Root, *testHost) {
	host := newTestHost(w, h)
	r := NewRoot(host, testTheme(t, Light))
	r.SetContent(content)
	r.Layout()
	return r, host
}

// snapshot writes the root's frame to $RADUI_SNAP/name.png when that
// variable is set, for looking at by eye.
func snapshot(t testing.TB, r *Root, name string) {
	dir := os.Getenv("RADUI_SNAP")
	if dir == "" {
		return
	}
	h := r.host.(*testHost)
	fb := h.Framebuffer()
	r.Paint(fb)
	f, err := os.Create(dir + "/" + name + ".png")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	png.Encode(f, fb)
}

// event helpers: window coordinates.
func move(r *Root, x, y float64) {
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: x, Y: y})
}
func click(r *Root, x, y float64) {
	move(r, x, y)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: y})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: x, Y: y})
}
func press(r *Root, k window.Key, mods window.Mods) {
	r.Handle(window.KeyEvent{Key: k, Pressed: true, Mods: mods})
	r.Handle(window.KeyEvent{Key: k, Pressed: false, Mods: mods})
}
func typeText(r *Root, s string) { r.Handle(window.TextEvent{Text: s}) }
