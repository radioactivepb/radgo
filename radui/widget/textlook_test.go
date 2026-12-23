package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/font/fontconfig"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

func TestDesktopTextLook(t *testing.T) {
	type rend = fontconfig.Rendering
	const slight, grey, rgb, bgr = text.HintingSlight, text.SubpixelNone, text.SubpixelRGB, text.SubpixelBGR
	kde := rend{Antialias: fontconfig.On, Hinting: fontconfig.On, HintStyle: fontconfig.HintSlight, Subpixel: fontconfig.SubpixelRGB, LCDFilter: fontconfig.LCDDefault}
	with := func(f func(*rend)) rend { r := kde; f(&r); return r }
	for _, tc := range []struct {
		name   string
		d      rend
		screen window.Subpixel
		want   textLook
	}{
		{"nothing set", rend{}, window.SubpixelRGB, textLook{}},
		{"the screen is not known", kde, window.SubpixelUnknown, textLook{slight, rgb, 0}},
		{"the screen can't", kde, window.SubpixelNone, textLook{slight, grey, 0}},
		{"the screen knows better", kde, window.SubpixelBGR, textLook{slight, bgr, 0}},
		{"bgr", with(func(r *rend) { r.Subpixel = fontconfig.SubpixelBGR }), window.SubpixelUnknown, textLook{slight, bgr, 0}},
		{"vertical", with(func(r *rend) { r.Subpixel = fontconfig.SubpixelVRGB }), window.SubpixelRGB, textLook{slight, grey, 0}},
		{"grey", with(func(r *rend) { r.Subpixel = fontconfig.SubpixelNone }), window.SubpixelRGB, textLook{slight, grey, 0}},
		{"full hinting", with(func(r *rend) { r.HintStyle = fontconfig.HintFull }), window.SubpixelRGB, textLook{slight, rgb, 0}},
		{"style none", with(func(r *rend) { r.HintStyle = fontconfig.HintNone }), window.SubpixelRGB, textLook{0, rgb, 0}},
		{"hinting off", with(func(r *rend) { r.Hinting = fontconfig.Off }), window.SubpixelRGB, textLook{0, rgb, 0}},
		{"no antialiasing", with(func(r *rend) { r.Antialias = fontconfig.Off }), window.SubpixelRGB, textLook{slight, grey, 0}},
		{"light filter", with(func(r *rend) { r.LCDFilter = fontconfig.LCDLight }), window.SubpixelRGB, textLook{slight, rgb, text.LCDFilterLight}},
	} {
		if got := desktopTextLook(tc.d, tc.screen); got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

// lookHost is a host whose screen has the given look.
type lookHost struct {
	*agedHost
	look textLook
}

func (h *lookHost) TextRendering() (text.Hinting, text.Subpixel, text.LCDFilter) {
	return h.look.hinting, h.look.subpixel, h.look.filter
}

func coloured(s *gfx.Surface) bool {
	for i := 0; i < len(s.Pix); i += 4 {
		if s.Pix[i] != s.Pix[i+1] || s.Pix[i] != s.Pix[i+2] {
			return true
		}
	}
	return false
}

// The host's look reaches the framebuffer and nothing else, a change of
// it repaints everything, and the theme can switch it off.
func TestTextRenderingHost(t *testing.T) {
	h := &lookHost{agedHost: newAgedHost(120, 60, 1)}
	th := testTheme(t, Light)
	th.Window, th.Text = gfx.RGB(255, 255, 255), gfx.RGB(0, 0, 0)
	r := NewRoot(h, th)
	r.SetContent(Column(NewLabel("Illumine"), NewLabel("exact")).WithPadding(Pad(8)))
	frame := func() *gfx.Surface {
		t.Helper()
		n := h.presents
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
		if h.presents != n+1 {
			t.Fatalf("%d frames painted, want 1", h.presents-n)
		}
		s := gfx.NewSurface(h.shown.W, h.shown.H)
		copy(s.Pix, h.shown.Pix)
		return s
	}
	same := func(a, b *gfx.Surface) bool { n, _ := diffPixels(a, b); return n == 0 }
	paint := func() *gfx.Surface {
		s := gfx.NewSurface(h.w, h.h)
		r.Paint(s)
		return s
	}
	plain := frame()
	if coloured(plain) || !same(plain, paint()) {
		t.Fatal("a host with no wishes: text is not plain")
	}

	h.look.hinting = text.HintingSlight
	hinted := frame()
	if coloured(hinted) || same(hinted, plain) || !same(hinted, paint()) {
		t.Error("hinting: Frame and Paint do not both hint")
	}
	h.look.subpixel = text.SubpixelRGB
	rgb := frame()
	if !coloured(rgb) {
		t.Error("subpixel: the frame is grey")
	}
	if !same(paint(), hinted) {
		t.Error("subpixel: Paint on a surface of the caller is not grey")
	}
	r.Paint(h.shown) // the framebuffer itself, but not in Frame
	if coloured(h.shown) {
		t.Error("subpixel: Paint outside a frame is coloured")
	}
	r.damageAll()
	frame()
	content := gfx.NewSurface(h.w, h.h)
	content.Clear(th.Window)
	r.PaintContent(content, gfx.Rect{W: float64(h.w), H: float64(h.h)})
	if !same(content, plain) {
		t.Error("PaintContent fits text to pixels")
	}
	h.look.filter = text.LCDFilterLight
	if s := frame(); !coloured(s) || same(s, rgb) {
		t.Error("the light filter changes nothing")
	}
	if err := r.Frame(); err != nil || r.dirty {
		t.Error("an unchanged look repaints")
	}

	th.NoSubpixelText = true
	if s := frame(); !same(s, hinted) {
		t.Error("NoSubpixelText: not grey hinted text")
	}
	th.NoTextHinting = true
	if s := frame(); !same(s, plain) {
		t.Error("NoTextHinting: not plain text")
	}
}

type lookPopHost struct{ *popupHost }

func (h *lookPopHost) TextRendering() (text.Hinting, text.Subpixel, text.LCDFilter) {
	return text.HintingSlight, text.SubpixelRGB, 0
}

// A popup opened by a frame's own layout has the look from its first frame.
func TestPopupFirstFrameLook(t *testing.T) {
	r, host, _ := newPopupRoot(t)
	r.host = &lookPopHost{host}
	r.newPopup = func(parent popupWindow, o window.PopupOptions) (popupWindow, error) {
		p := &popupHost{testHost: newTestHost(1, 1), margin: o.Margin, parent: host, log: &[]string{}, name: "menu"}
		p.place(o.Anchor, o.Side, o.Width, o.Height)
		return p, nil
	}
	r.SetContent(NewLabel("content"))
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	r.PopupMenuAt([]*MenuItem{{Label: "Illumine"}, {Label: "More"}}, gfx.Rect{X: 40, Y: 180, W: 60, H: 20}, window.PopupBelow, nil)
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	l := r.layers[0]
	pop := l.win.(*popupHost)
	first := gfx.NewSurface(pop.fb.W, pop.fb.H)
	copy(first.Pix, pop.fb.Pix)
	l.pdirty = true
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	if n, at := diffPixels(first, pop.fb); n > 0 || pop.presents != 2 {
		t.Errorf("the second frame (%d presents) differs in %d pixels, first %s", pop.presents, n, at)
	}
	if l.textLook != r.textLook || l.textLook.subpixel != text.SubpixelRGB {
		t.Errorf("popup look %+v, window %+v", l.textLook, r.textLook)
	}
}

// Windows always hints and has ClearType where the user has it on.
func TestWindowsTextLook(t *testing.T) {
	for screen, want := range map[window.Subpixel]text.Subpixel{
		window.SubpixelUnknown: text.SubpixelNone, window.SubpixelNone: text.SubpixelNone,
		window.SubpixelRGB: text.SubpixelRGB, window.SubpixelBGR: text.SubpixelBGR,
	} {
		if got := windowsTextLook(screen); got != (textLook{text.HintingSlight, want, text.LCDFilterLight}) {
			t.Errorf("screen %d: %+v", screen, got)
		}
	}
}
