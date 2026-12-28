package window

import (
	"image"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/internal/x11/x11test"
	"git.radon.win/radon/radgo/radui/gfx"
)

// wlRegions is what the fake compositor would know of a surface's regions,
// read from the requests so far.
type wlRegions struct {
	opaque, blur         []image.Rectangle // committed; nil none
	nextOpaque, nextBlur []image.Rectangle
	opaques, blurs       int // requests that set them
}

func regionsOf(s *wlFake, surface uint32) wlRegions {
	s.mu.Lock()
	defer s.mu.Unlock()
	regions := map[uint32][]image.Rectangle{}
	effects := map[uint32]uint32{} // blur objects of both protocols -> surface
	kwin := map[uint32][]image.Rectangle{}
	var o wlRegions
	for _, r := range s.reqs {
		u := func(i int) uint32 { return wle.Uint32(r.args[4*i:]) }
		_, isRegion := regions[r.id]
		of, isEffect := effects[r.id]
		_, isKWin := kwin[r.id]
		switch {
		case r.iface == "wl_compositor" && r.op == 1:
			regions[u(0)] = []image.Rectangle{}
		case isRegion && r.op == 1:
			x, y := int(int32(u(0))), int(int32(u(1)))
			regions[r.id] = append(regions[r.id], image.Rect(x, y, x+int(u(2)), y+int(u(3))))
		case r.iface == "ext_background_effect_manager_v1" && r.op == 1:
			effects[u(0)] = u(1)
		case r.iface == "org_kde_kwin_blur_manager" && r.op == 0:
			effects[u(0)], kwin[u(0)] = u(1), nil
		case r.iface == "org_kde_kwin_blur_manager" && r.op == 1 && u(0) == surface: // unset
			o.nextBlur = nil
		case isKWin && r.op == 1:
			kwin[r.id] = regions[u(0)]
		case isKWin && r.op == 0 && of == surface: // commit
			o.nextBlur = kwin[r.id]
			o.blurs++
		case isEffect && !isKWin && of == surface && r.op == 1:
			o.nextBlur = regions[u(0)]
			o.blurs++
		case isEffect && !isKWin && of == surface && r.op == 0: // destroy
			o.nextBlur = nil
		case r.iface == "wl_surface" && r.id == surface && r.op == 4:
			o.nextOpaque = regions[u(0)]
			o.opaques++
		case r.iface == "wl_surface" && r.id == surface && r.op == 6:
			o.opaque, o.blur = o.nextOpaque, o.nextBlur
		}
	}
	return o
}

// effectsTest is a window over the fake compositor.
type effectsTest struct {
	*testing.T
	a  *App
	w  *Window
	ww *wlWindow
	s  *wlFake
	f  *renderWl
}

func newEffectsTest(t *testing.T, fake renderWlOptions, o Options) *effectsTest {
	t.Helper()
	s, f := newRenderWl(t, fake)
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	t.Cleanup(a.Close)
	o.Width, o.Height = 300, 200
	if o.Corners == CornersAuto {
		o.Corners = CornersSquare // not what the desktop that runs the test has
	}
	w, err := a.NewWindow(o)
	if err != nil {
		t.Fatal(err)
	}
	return &effectsTest{t, a, w, w.be.(*wlWindow), s, f}
}

// frame draws the window in c, or shows damage with c in it.
func (x *effectsTest) frame(c gfx.Color, damage ...gfx.Rect) wlRegions {
	x.Helper()
	fb := x.w.Framebuffer()
	var err error
	if damage == nil {
		fb.Clear(c)
		err = x.w.Present()
	} else {
		for _, r := range damage {
			fb.Save()
			fb.ClipRect(r)
			fb.Clear(c)
			fb.Restore()
		}
		err = x.w.PresentDamage(damage...)
	}
	if err != nil {
		x.Fatal(err)
	}
	return x.regions()
}

func (x *effectsTest) regions() wlRegions {
	x.Helper()
	if err := x.ww.b.conn.Roundtrip(); err != nil {
		x.Fatal(err)
	}
	return regionsOf(x.s, x.ww.surface.ID())
}

func (x *effectsTest) want(what string, got []image.Rectangle, want ...image.Rectangle) {
	x.Helper()
	if !slices.Equal(got, want) {
		x.Errorf("%s: region %v, want %v", what, got, want)
	}
}

var (
	opaqueRed = gfx.RGB(200, 0, 0)
	seeRed    = gfx.RGBA(200, 0, 0, 128)
)

// Without a word from the app, the pixels say whether the window is opaque.
func TestOpaqueRegionByPixels(t *testing.T) {
	x := newEffectsTest(t, renderWlOptions{serverDeco: true}, Options{})
	all := image.Rect(0, 0, 300, 200)
	dot := gfx.Rect{X: 299, Y: 199, W: 1, H: 1}
	x.want("opaque", x.frame(opaqueRed).opaque, all)
	x.want("damage", x.frame(opaqueRed, dot).opaque, all)
	r := x.frame(opaqueRed)
	if r.opaques != 1 {
		t.Errorf("sent %d times for one region", r.opaques)
	}
	x.want("a see-through pixel", x.frame(seeRed, dot).opaque)
	x.want("still there", x.frame(opaqueRed, gfx.Rect{W: 5, H: 5}).opaque)
	x.want("opaque again", x.frame(opaqueRed).opaque, all)
	x.w.SetSize(400, 250)
	x.want("resized", x.frame(opaqueRed).opaque, image.Rect(0, 0, 400, 250))
	x.w.Hide()
	x.w.Show()
	x.want("shown again", x.frame(opaqueRed).opaque, image.Rect(0, 0, 400, 250))
}

func TestSetTranslucent(t *testing.T) {
	all := image.Rect(0, 0, 300, 200)
	x := newEffectsTest(t, renderWlOptions{serverDeco: true}, Options{Translucent: true})
	if !x.w.Translucent() {
		t.Error("Translucent() is false")
	}
	x.want("Options.Translucent", x.frame(opaqueRed).opaque)
	if !x.w.SetTranslucent(false) || x.w.Translucent() || !x.w.NeedsFrame() {
		t.Error("SetTranslucent(false) not taken")
	}
	x.want("before the next frame", x.regions().opaque)
	x.want("the app says opaque", x.frame(seeRed).opaque, all)
	x.w.SetTranslucent(true)
	x.want("before the next frame", x.regions().opaque, all)
	x.want("translucent", x.frame(seeRed).opaque)
	if !x.w.SetTranslucent(true) || x.w.NeedsFrame() {
		t.Error("refused, or a frame for nothing")
	}
	x.w.Close()
	if x.w.SetTranslucent(false) {
		t.Error("a closed window took SetTranslucent")
	}
}

// Nothing shows through a window on X11, and the app is told so.
func TestSetTranslucentX11(t *testing.T) {
	_, a, _ := x11Fake(t, x11test.Options{})
	w, err := a.NewWindow(Options{Width: 100, Height: 80, Translucent: true})
	if err != nil {
		t.Fatal(err)
	}
	if w.Translucent() || w.SetTranslucent(true) || w.SetTranslucent(false) || w.Translucent() {
		t.Error("the window claims to be translucent")
	}
	p, err := w.NewPopup(PopupOptions{Width: 50, Height: 40})
	if err != nil {
		t.Fatal(err)
	}
	if p.Translucent() {
		t.Error("the popup claims to be translucent")
	}
}

// RadUI's border: its title bar is opaque, its shadow not, and at a
// fractional scale units that are covered in part are left out.
func TestOpaqueRegionBorder(t *testing.T) {
	x := newEffectsTest(t, renderWlOptions{fractional: true}, Options{})
	x.want("scale 1", x.frame(opaqueRed).opaque, image.Rect(10, 42, 310, 242), image.Rect(10, 10, 310, 42))
	for _, s120 := range []uint32{132, 150, 180, 200, 240} {
		x.s.send(x.f.fracID(x.ww.surface.ID()), 0, s120)
		wlPump(t, x.a, "scale", func() bool { return x.w.Scale() == float64(s120)/120 })
		rs := x.frame(opaqueRed).opaque
		if len(rs) != 2 {
			t.Fatalf("scale %d: region %v", s120, rs)
		}
		var shown *shmBuffer
		for _, sb := range x.ww.buffers {
			if sb.frame == x.ww.presents {
				shown = sb
			}
		}
		sx, sy := float64(shown.w)/320, float64(shown.h)/252
		for _, r := range rs {
			// Every pixel that the region touches must be opaque.
			px := image.Rect(int(float64(r.Min.X)*sx+1e-6), int(float64(r.Min.Y)*sy+1e-6),
				int(float64(r.Max.X)*sx+1-1e-6), int(float64(r.Max.Y)*sy+1-1e-6))
			if !opaquePixels(shown.surf, px) {
				t.Errorf("scale %d: %v covers see-through pixels (%v)", s120, r, px)
			}
			if r.Dx() < 298 {
				t.Errorf("scale %d: %v leaves too much out", s120, r)
			}
		}
	}
}

func TestOpaqueRegionRenderer(t *testing.T) {
	r := newFakeRenderer(t)
	x := newEffectsTest(t, renderWlOptions{serverDeco: true}, Options{Renderer: r})
	all := image.Rect(0, 0, 300, 200)
	draw := func() []image.Rectangle {
		t.Helper()
		for i := 0; ; i++ {
			for range x.a.PollTimeout(5 * time.Millisecond) {
			}
			if x.w.BeginFrame() != nil {
				break
			}
			if i > 100 {
				t.Fatal("no canvas")
			}
		}
		if err := x.w.Present(); err != nil {
			t.Fatal(err)
		}
		return x.regions().opaque
	}
	x.want("a Renderer", draw(), all)
	if r.window().options.Translucent {
		t.Error("made translucent")
	}
	x.w.SetTranslucent(true)
	x.want("translucent", draw())
	if r.made() != 2 || !r.window().options.Translucent {
		t.Errorf("%d windows made, translucent %v", r.made(), r.window().options.Translucent)
	}
	for range 3 {
		x.w.SetTranslucent(false)
		x.want("opaque", draw(), all)
		x.w.SetTranslucent(true)
		x.want("translucent", draw())
	}
	if r.made() != 2 {
		t.Errorf("%d windows made for a switch", r.made())
	}
}

func TestBlurExt(t *testing.T) {
	x := newEffectsTest(t, renderWlOptions{globals: []wlFakeGlobal{
		{"ext_background_effect_manager_v1", 1}, {"org_kde_kwin_blur_manager", 1}}}, Options{Translucent: true})
	ext := x.ww.b.effects.ext
	if ext == nil {
		t.Fatal("not bound")
	}
	caps := func(v uint32) {
		t.Helper()
		x.s.send(ext.ID(), 0, v)
		wlPump(t, x.a, "capabilities", func() bool { return ext.Capabilities == v })
	}
	at := image.Rect(10, 42, 310, 242) // not RadUI's title bar and shadow
	caps(1)
	if !x.w.SetBlur(true) {
		t.Error("can't blur")
	}
	x.want("before a frame", x.regions().blur)
	r := x.frame(seeRed)
	x.want("on", r.blur, at)
	if r = x.frame(seeRed); r.blurs != 1 {
		t.Errorf("sent %d times", r.blurs)
	}
	x.w.SetSize(400, 250)
	x.want("resized", x.frame(seeRed).blur, image.Rect(10, 42, 410, 292))
	x.w.Hide()
	x.w.Show()
	x.want("shown again", x.frame(seeRed).blur, image.Rect(10, 42, 410, 292))
	x.w.SetSize(300, 200)
	x.frame(seeRed)
	x.w.SetBlur(false)
	x.want("off", x.frame(seeRed).blur)
	x.w.SetBlur(true)
	x.want("on again", x.frame(seeRed).blur, at)

	// The compositor stops, so KWin's protocol is the next best.
	x.ww.b.effectRemoved(x.ww.b.effects.kwinName)
	caps(0)
	if x.w.SetBlur(true) {
		t.Error("it can still blur")
	}
	x.want("not offered", x.frame(seeRed).blur)
	caps(1)
	if !x.w.NeedsFrame() {
		t.Error("no frame for the blur that is offered again")
	}
	x.want("offered again", x.frame(seeRed).blur, at)
}

// KWin's global comes and goes with its Blur effect.
func TestBlurKWin(t *testing.T) {
	x := newEffectsTest(t, renderWlOptions{serverDeco: true}, Options{Translucent: true})
	x.frame(seeRed)
	if x.w.SetBlur(true) {
		t.Error("blur without a protocol")
	}
	x.want("no protocol", x.frame(seeRed).blur)
	reg := x.ww.b.reg.ID()
	for i, name := range []uint32{300, 301} {
		x.s.send(reg, 0, name, "org_kde_kwin_blur_manager", uint32(1))
		wlPump(t, x.a, "global", func() bool { return x.ww.b.effects.kwin != nil })
		if !x.w.NeedsFrame() {
			t.Errorf("%d: no frame for the blur that is offered", i)
		}
		x.want("offered", x.frame(seeRed).blur, image.Rect(0, 0, 300, 200))
		n := x.regions().blurs
		x.w.SetSize(320, 200)
		r := x.frame(seeRed)
		x.want("resized", r.blur, image.Rect(0, 0, 320, 200))
		if r.blurs != n+1 {
			t.Errorf("sent %d times for a resize", r.blurs-n)
		}
		x.w.SetSize(300, 200)
		x.frame(seeRed)
		x.s.send(reg, 1, name)
		wlPump(t, x.a, "removal", func() bool { return x.ww.b.effects.kwin == nil })
		x.want("taken away", x.frame(seeRed).blur)
	}
}

func TestEffectsPopup(t *testing.T) {
	x := newEffectsTest(t, renderWlOptions{globals: []wlFakeGlobal{{"org_kde_kwin_blur_manager", 1}}}, Options{})
	x.frame(opaqueRed)
	p, err := x.w.NewPopup(PopupOptions{Width: 50, Height: 40})
	if err != nil {
		t.Fatal(err)
	}
	if p.SetTranslucent(false) || !p.Translucent() || p.SetBlur(true) {
		t.Error("a popup took SetTranslucent or SetBlur")
	}
	p.Framebuffer().Clear(opaqueRed)
	if err := p.Present(); err != nil {
		t.Fatal(err)
	}
	x.ww.b.conn.Roundtrip()
	x.want("popup", regionsOf(x.s, p.be.(*wlWindow).surface.ID()).opaque)
	p.Close()
	if x.w.SetBlur(true); !x.w.NeedsFrame() {
		t.Error("no blur for the window")
	}
	x.w.Close()
	if x.w.SetBlur(true) {
		t.Error("a closed window took SetBlur")
	}
}

func TestOpaquePixels(t *testing.T) {
	s := gfx.NewSurface(37, 5)
	s.Clear(opaqueRed)
	all := image.Rect(0, 0, 37, 5)
	if !opaquePixels(s, all) || !opaquePixels(s, image.Rectangle{}) {
		t.Fatal("opaque pixels not seen as such")
	}
	for i := 3; i < len(s.Pix); i += 4 {
		s.Pix[i] = 0xfe
		if opaquePixels(s, all) {
			t.Fatalf("byte %d missed", i)
		}
		if x, y := i%s.Stride/4, i/s.Stride; !opaquePixels(s, image.Rect(0, 0, 37, y)) || !opaquePixels(s, image.Rect(x+1, 0, 37, 5)) {
			t.Fatalf("byte %d is outside", i)
		}
		s.Pix[i] = 0xff
	}
}

func BenchmarkOpaquePixels(b *testing.B) {
	s := gfx.NewSurface(3840, 2160)
	s.Clear(opaqueRed)
	b.SetBytes(int64(len(s.Pix)))
	for b.Loop() {
		opaquePixels(s, image.Rect(0, 0, s.W, s.H))
	}
}
