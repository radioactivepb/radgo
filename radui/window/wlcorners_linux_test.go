package window

import (
	"bytes"
	"errors"
	"image"
	"math/rand/v2"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/platform/wayland"
)

func TestDesktopCorners(t *testing.T) {
	session := func(v string) string { return "[Desktop Entry]\nName=Plasma\nX-KDE-PluginInfo-Version=" + v + "\n" }
	const user, sys, start = "/home/u/.config/", "/etc/xdg/", "/usr/share/wayland-sessions/plasma.desktop"
	for _, c := range []struct {
		name  string
		env   map[string]string
		files map[string]string
		want  wlRadii
	}{
		{"none", nil, nil, wlRadii{}},
		{"sway", map[string]string{"XDG_CURRENT_DESKTOP": "sway"}, nil, wlRadii{}},
		{"GNOME", map[string]string{"XDG_CURRENT_DESKTOP": "ubuntu:GNOME"}, nil, wlRadii{15, 15}},
		{"KDE", nil, map[string]string{start: session("6.8.1")}, wlRadii{5, 5}},
		{"KDE 6.10", nil, map[string]string{start: session("6.10.0")}, wlRadii{5, 5}},
		{"KDE 7", nil, map[string]string{start: session("7.0.0")}, wlRadii{5, 5}},
		{"KDE 6.4", nil, map[string]string{start: session("6.4.5")}, wlRadii{top: 5}},
		{"KDE 6.0", nil, map[string]string{start: session("6.0.0")}, wlRadii{top: 4}},
		{"KDE 5", nil, map[string]string{"/usr/share/wayland-sessions/plasmawayland.desktop": session("5.27.12")}, wlRadii{top: 4}},
		{"KDE 5 from a sandbox", map[string]string{"KDE_SESSION_VERSION": "5"}, nil, wlRadii{top: 4}},
		{"KDE from a sandbox", map[string]string{"KDE_SESSION_VERSION": "6"}, nil, wlRadii{5, 5}},
		{"lower ones off", nil, map[string]string{user + "breezerc": "[Common]\nRoundedCorners=false\n"}, wlRadii{top: 5}},
		{"another decoration", nil, map[string]string{user + "kwinrc": "[Other]\nlibrary=x\n[org.kde.kdecoration2]\nlibrary=org.kde.kwin.aurorae\n"}, wlRadii{}},
		{"the system's", nil, map[string]string{sys + "kwinrc": "[org.kde.kdecoration2][$i]\nlibrary[$i]=org.kde.oxygen\n"}, wlRadii{}},
		{"the user's wins", nil, map[string]string{sys + "kwinrc": "[org.kde.kdecoration2]\nlibrary=org.kde.oxygen\n",
			user + "kwinrc": "[org.kde.kdecoration2]\nlibrary=org.kde.breeze\n"}, wlRadii{5, 5}},
		{"no decorations", nil, map[string]string{user + "kwinrc": "[org.kde.kdecoration2]\nNoPlugin=true\n"}, wlRadii{}},
	} {
		env := func(k string) string {
			if v, ok := c.env[k]; ok || c.name == "none" {
				return v
			}
			return map[string]string{"HOME": "/home/u", "XDG_CURRENT_DESKTOP": "KDE"}[k]
		}
		got := readDesktopCorners(env, func(name string) ([]byte, error) {
			if s, ok := c.files[name]; ok {
				return []byte(s), nil
			}
			return nil, errors.New("no such file")
		})
		if got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// shownBuffer returns the buffer with the frame presented last.
func shownBuffer(t *testing.T, ww *wlWindow) *shmBuffer {
	t.Helper()
	for _, sb := range ww.buffers {
		if sb.frame == ww.presents {
			return sb
		}
	}
	t.Fatal("no buffer is shown")
	return nil
}

// freeOthers gives the buffers back that aren't shown, as a compositor does.
func freeOthers(ww *wlWindow) {
	for _, sb := range ww.buffers {
		sb.busy = sb.frame == ww.presents
	}
}

// An app that draws only what has changed never meets the cut corners, and
// what is shown is what it drew, with each corner cut once.
func TestRoundCornersPixels(t *testing.T) {
	t.Setenv("XDG_CURRENT_DESKTOP", "GNOME")
	for _, o := range []Options{{}, {CustomTitleBar: true}, {Undecorated: true}} {
		for _, s120 := range []uint32{120, 150, 200} {
			x := newEffectsTest(t, renderWlOptions{fractional: true}, o)
			x.s.send(x.f.fracID(x.ww.surface.ID()), 0, s120)
			wlPump(t, x.a, "scale", func() bool { return x.w.Scale() == float64(s120)/120 })
			fw, fh := x.w.FramebufferSize()
			ref := gfx.NewSurface(fw, fh)
			rnd := rand.New(rand.NewPCG(1, uint64(s120)))
			for i := range 40 {
				fb := x.w.Framebuffer()
				if fb.W != fw || fb.H != fh {
					t.Fatalf("framebuffer %dx%d", fb.W, fb.H)
				}
				if age := x.w.FramebufferAge(); i > 0 && (age != 1 || x.w.PreviousFrame() != fb) {
					t.Fatalf("frame %d: age %d", i, age)
				}
				r := gfx.Rect{W: 300, H: 200}
				if i > 0 {
					r = gfx.Rect{X: float64(rnd.IntN(290)), Y: float64(rnd.IntN(190)), W: float64(1 + rnd.IntN(40)), H: float64(1 + rnd.IntN(40))}
					if i%3 == 0 {
						r.X, r.Y = 0, 0
					}
				}
				c := gfx.RGB(uint8(rnd.IntN(256)), uint8(rnd.IntN(256)), 77)
				for _, s := range []*gfx.Surface{fb, ref} {
					s.ResetState()
					for _, d := range deviceRects([]gfx.Rect{r}, x.w.Scale(), image.Rect(0, 0, fw, fh)) {
						s.FillRect(gfx.Rect{X: float64(d.Min.X), Y: float64(d.Min.Y), W: float64(d.Dx()), H: float64(d.Dy())}, c)
					}
				}
				if !bytes.Equal(fb.Pix, ref.Pix) {
					t.Fatalf("frame %d: the app's pixels have changed", i)
				}
				var err error
				if i == 0 {
					err = x.w.Present()
				} else {
					err = x.w.PresentDamage(r)
				}
				if err != nil {
					t.Fatal(err)
				}
				sb := shownBuffer(t, x.ww)
				want := gfx.NewSurface(sb.w, sb.h)
				want.CopyFrom(ref, 0, 0, fw, fh, sb.viewAt[0], sb.viewAt[1])
				if x.ww.ownFrame() {
					x.ww.drawDecorations(want)
				}
				_, list := x.ww.cornersFor(fw, fh, sb.viewAt[0], sb.viewAt[1]-sb.viewAt[0])
				if len(list) != 4 {
					t.Fatalf("%d corners", len(list))
				}
				for _, c := range list {
					if c.at.Min.Y >= sb.viewAt[1] {
						c.apply(want)
					}
				}
				if !bytes.Equal(sb.surf.Pix, want.Pix) {
					t.Fatalf("%+v scale %d frame %d: other pixels than drawn anew", o, s120, i)
				}
				if i%4 == 0 && len(x.ww.buffers) < 3 {
					continue // so that there comes a third one
				}
				freeOthers(x.ww)
				if n := len(x.ww.buffers); n > 2 {
					x.ww.buffers[rnd.IntN(n)].busy = true // its frame gets older
				}
			}
			// The very corner is gone, and the middle of the edge isn't.
			sb, m := shownBuffer(t, x.ww), x.ww.marginW()
			at := scaled(m, x.w.Scale())
			if a := sb.surf.Pixel(at, at).A; m == 0 && a != 0 || a > 60 {
				t.Errorf("%+v: alpha %d at the corner", o, a)
			}
			if a := sb.surf.Pixel(at, sb.h/2).A; a != 255 {
				t.Errorf("%+v: alpha %d at the edge", o, a)
			}
			x.a.Close()
		}
	}
}

func TestRoundCornersStates(t *testing.T) {
	t.Setenv("XDG_CURRENT_DESKTOP", "GNOME")
	d := newDecoWl(t, false, 0, Options{Width: 300, Height: 200, CustomTitleBar: true})
	d.settle()
	want := func(what string, r wlRadii) {
		t.Helper()
		if got := d.ww.corners(); got != r {
			t.Errorf("%s: %v, want %v", what, got, r)
		}
		d.w.Framebuffer().Clear(opaqueRed)
		if err := d.w.Present(); err != nil {
			t.Fatal(err)
		}
		if round := d.ww.back.s != nil; round != (r != wlRadii{}) {
			t.Errorf("%s: drawn apart: %v", what, round)
		}
		sb := shownBuffer(t, d.ww)
		freeOthers(d.ww)
		if a := sb.surf.Pixel(sb.viewAt[0], sb.viewAt[1]).A; (a == 255) != (r.top == 0) {
			t.Errorf("%s: alpha %d at the corner", what, a)
		}
	}
	want("open", wlRadii{15, 15})
	d.configure(800, 600, wayland.StateMaximized)
	want("maximized", wlRadii{})
	d.configure(300, 200)
	want("back", wlRadii{15, 15})
	d.configure(300, 200, wayland.StateTiledLeft)
	want("tiled", wlRadii{})
	if d.w.FramebufferAge() == 1 {
		t.Error("the cut buffers count as frames")
	}
	d.configure(300, 200)
	d.w.SetCorners(CornersSquare)
	if !d.w.NeedsFrame() || d.w.Corners() != CornersSquare {
		t.Error("SetCorners not taken")
	}
	want("square", wlRadii{})
	d.w.SetCorners(CornersRound)
	want("round", wlRadii{15, 15})
	d.w.SetDecorated(false)
	want("bare", wlRadii{15, 15})
	d.w.SetCorners(CornersAuto)
	d.w.SetTranslucent(true)
	want("bare and translucent", wlRadii{})
	if d.w.SetCorners(9) {
		t.Error("took a value that there isn't")
	}
	held := d.w.Framebuffer()
	d.w.Close()
	if d.w.SetCorners(CornersRound) {
		t.Error("a closed window took SetCorners")
	}
	held.Clear(opaqueRed)
}

// The compositor's own frame has the compositor's corners.
func TestRoundCornersServerSide(t *testing.T) {
	t.Setenv("XDG_CURRENT_DESKTOP", "KDE")
	x := newEffectsTest(t, renderWlOptions{serverDeco: true}, Options{Corners: CornersRound})
	x.frame(opaqueRed)
	if r := x.ww.corners(); r != (wlRadii{}) {
		t.Errorf("corners %v", r)
	}
}

// Regions leave the corners out.
func TestRoundCornersRegions(t *testing.T) {
	t.Setenv("XDG_CURRENT_DESKTOP", "GNOME")
	for _, o := range []Options{{}, {CustomTitleBar: true}, {Undecorated: true}} {
		x := newEffectsTest(t, renderWlOptions{}, o)
		rs := x.frame(opaqueRed).opaque
		sb, n := shownBuffer(t, x.ww), 0
		for _, r := range rs {
			n += r.Dx() * r.Dy()
			if !opaquePixels(sb.surf, r) {
				t.Errorf("%+v: %v is see-through", o, r)
			}
		}
		if all := 300 * (200 + x.ww.titleH()); n < all-4*15*15 {
			t.Errorf("%+v: %v leaves too much out", o, rs)
		}
	}
	round := roundedRows(image.Rect(0, 0, 100, 100), wlRadii{10, 0})
	n := 0
	for _, r := range round {
		n += r.Dx() * r.Dy()
	}
	if n < 10000-60 || n > 10000-30 { // 2 * (100 - 25π) = 42.9
		t.Errorf("%d of 10000 units with two corners off", n)
	}
}

func TestRoundCornersHit(t *testing.T) {
	t.Setenv("XDG_CURRENT_DESKTOP", "GNOME")
	ww := testCSDWindow()
	const m, tt = decoMargin, decoTitle
	for _, c := range []struct {
		x, y  float64
		part  decoPart
		edges uint32
	}{
		{m + 1, m + 1, partEdge, wayland.EdgeTopLeft},
		{m + 299, m + 1, partEdge, wayland.EdgeTopRight}, // not the close button
		{m + 1, m + tt + 199, partEdge, wayland.EdgeBottomLeft},
		{m + 299, m + tt + 199, partEdge, wayland.EdgeBottomRight},
		{m + 6, m + 6, partTitle, 0},
		{m + 1, m + tt + 100, partContent, 0},
		{m + 150, m + tt + 199, partContent, 0},
	} {
		if p, e := ww.hit(c.x, c.y); p != c.part || e != c.edges {
			t.Errorf("hit(%v,%v) = %d %d, want %d %d", c.x, c.y, p, e, c.part, c.edges)
		}
	}
}

func TestRoundCornersRenderer(t *testing.T) {
	t.Setenv("XDG_CURRENT_DESKTOP", "GNOME")
	f := newRenderFixture(t, renderWlOptions{}, Options{Width: 160, Height: 90, Undecorated: true})
	f.frame()
	rw := f.r.window()
	if !rw.options.Decorated {
		t.Error("the buffers have no alpha")
	}
	if len(rw.corners) != 4 || rw.corners[3].At != image.Pt(145, 75) {
		t.Fatalf("corners %+v", rw.corners)
	}
	f.frame(gfx.Rect{W: 1, H: 1})
	if d := rw.ends[len(rw.ends)-1].damage; len(d) != 1 {
		t.Errorf("damage %v", d)
	}
	f.w.SetCorners(CornersSquare)
	f.frame(gfx.Rect{W: 1, H: 1})
	rw = f.r.window()
	if d := rw.ends[len(rw.ends)-1].damage; len(rw.corners) != 0 || d != nil {
		t.Errorf("square: %d corners, damage %v", len(rw.corners), d)
	}
}
