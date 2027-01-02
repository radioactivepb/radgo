package effect

import (
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
)

func must(t testing.TB, layers ...Layer) *Effect {
	t.Helper()
	e, err := New(layers...)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func at(s *gfx.Surface, x, y int) color.RGBA {
	p := s.Pix[y*s.Stride+4*x:]
	return color.RGBA{p[2], p[1], p[0], p[3]}
}

func near(a, b color.RGBA, d int) bool {
	off := func(a, b uint8) bool { return int(a)-int(b) > d || int(b)-int(a) > d }
	return !off(a.R, b.R) && !off(a.G, b.G) && !off(a.B, b.B) && !off(a.A, b.A)
}

func TestPlace(t *testing.T) {
	e := must(t, Layer{Source: `void mainImage(out vec4 c, in vec2 p) { c = vec4(p / iResolution.xy, 0.25, 0.0); }`})
	for _, size := range []image.Point{{1, 1}, {7, 5}, {64, 33}, {301, 200}} {
		s := e.Render(size.X, size.Y)
		if s.W != size.X || s.H != size.Y {
			t.Fatalf("%v: got %d by %d", size, s.W, s.H)
		}
		for y := range s.H {
			for x := range s.W {
				want := color.RGBA{
					uint8((float64(x)+0.5)/float64(s.W)*255 + 0.5),
					uint8((float64(s.H-y)-0.5)/float64(s.H)*255 + 0.5), 64, 255}
				if got := at(s, x, y); !near(got, want, 1) {
					t.Fatalf("%v at %d,%d: %v, not %v", size, x, y, got, want)
				}
			}
		}
	}
	if e.Render(0, 5) != nil || e.Render(5, maxSide+1) != nil {
		t.Error("an impossible size gave a picture")
	}
}

// A layer that reads itself, or one after it, gets the last frame's picture;
// one that reads an earlier one gets this frame's.
func TestLayers(t *testing.T) {
	e := must(t,
		Layer{Name: "count", Float: true, Source: `void mainImage(out vec4 c, in vec2 p) {
			c = texelFetch(count, ivec2(p), 0) + vec4(1.0, 0.0, 0.0, 0.0);
			c.y = texelFetch(later, ivec2(0), 0).x; }`},
		Layer{Name: "later", Float: true, Size: image.Pt(1, 1), Source: `void mainImage(out vec4 c, in vec2 p) {
			c = vec4(texelFetch(count, ivec2(0), 0).x); }`},
		Layer{Source: `void mainImage(out vec4 c, in vec2 p) {
			c = vec4(texelFetch(count, ivec2(p), 0).xy, texelFetch(later, ivec2(0), 0).x, 0.0) / 255.0; }`},
	)
	for i := 1; i <= 20; i++ {
		s := e.Render(9, 9)
		if got, want := at(s, 4, 7), (color.RGBA{uint8(i), uint8(i - 1), uint8(i), 255}); got != want {
			t.Fatalf("frame %d: %v, not %v", i, got, want)
		}
	}
	// Another size keeps the picture.
	if got := at(e.Render(40, 25), 30, 20); got.R != 21 {
		t.Errorf("after another size: %v", got)
	}
	e.Reset()
	if got := at(e.Render(9, 9), 4, 4); got != (color.RGBA{1, 0, 1, 255}) {
		t.Errorf("after Reset: %v", got)
	}
}

// Numbers that are none must not stay in a layer that reads itself.
func TestNoNumber(t *testing.T) {
	for _, float := range []bool{false, true} {
		e := must(t,
			Layer{Name: "a", Float: float, Source: `void mainImage(out vec4 c, in vec2 p) {
				c = iFrame == 0 ? vec4(sqrt(-1.0), 1.0 / 0.0, -1.0 / 0.0, 0.5) : texelFetch(a, ivec2(p), 0); }`},
			Layer{Source: `void mainImage(out vec4 c, in vec2 p) {
				vec4 v = texelFetch(a, ivec2(p), 0);
				c = vec4(v.x == 0.0, v.y >= 1.0 && v.y < 1e6, v.z <= 0.0 && v.z > -1e6, 1.0); }`})
		e.Render(4, 4)
		if got := at(e.Render(4, 4), 1, 1); got != (color.RGBA{255, 255, 255, 255}) {
			t.Errorf("float %v: %v", float, got)
		}
	}
}

func TestSet(t *testing.T) {
	e := must(t, Layer{Source: `
		uniform float f; uniform ivec2 i; uniform bool b; uniform uint u; uniform mat2 m;
		uniform sampler2D data, cover;
		void mainImage(out vec4 c, in vec2 p) {
			vec2 q = p / iResolution.xy;
			if (p.y < 1.0) c = vec4(f, float(i.y) / 10.0, b ? 1.0 : 0.0, 1.0);
			else if (p.y < 2.0) c = vec4(float(u) / 10.0, m[1][0], m[0][1], 1.0);
			else if (p.y < 3.0) c = vec4(texture(data, vec2(q.x, 0.5)).r);
			else c = texture(cover, vec2(q.x, (p.y - 3.0) / 2.0));
		}`})
	ok := func(err error) {
		t.Helper()
		if err != nil {
			t.Error(err)
		}
	}
	ok(e.Set("f", 0.2))
	ok(e.Set("i", -3, 5))
	ok(e.Set("b", 1))
	ok(e.Set("u", 4))
	ok(e.Set("m", 0, 0.6, 0.8, 0))
	ok(e.SetData("data", []float32{0, 1}))
	cover := gfx.NewSurface(2, 2)
	for i, c := range [][4]byte{{0, 0, 255, 255}, {0, 255, 0, 255}, {255, 0, 0, 255}, {255, 255, 255, 255}} {
		copy(cover.Pix[i/2*cover.Stride+4*(i%2):], c[:])
	}
	ok(e.SetImage("cover", cover))
	s := e.Render(4, 5)
	for _, c := range []struct {
		x, y int
		want color.RGBA
	}{
		{0, 4, color.RGBA{51, 128, 255, 255}},
		{0, 3, color.RGBA{102, 204, 153, 255}},
		{0, 2, color.RGBA{0, 0, 0, 255}},
		{1, 2, color.RGBA{64, 64, 64, 255}},
		{3, 2, color.RGBA{255, 255, 255, 255}},
		{0, 0, color.RGBA{255, 0, 0, 255}}, // the cover stands upright
		{3, 0, color.RGBA{0, 255, 0, 255}},
		{0, 1, color.RGBA{0, 0, 255, 255}},
	} {
		if got := at(s, c.x, c.y); !near(got, c.want, 1) {
			t.Errorf("%d,%d: %v, not %v", c.x, c.y, got, c.want)
		}
	}
	for what, err := range map[string]error{
		"unknown":        e.Set("nothing", 1),
		"ours":           e.Set("iTime", 1),
		"count":          e.Set("i", 1),
		"kind":           e.Set("data", 1),
		"other kind":     e.SetData("f", nil),
		"too much":       e.SetData("data", make([]float32, maxSide+1)),
		"unknown image":  e.SetImage("nothing", nil),
		"unknown repeat": e.SetRepeat("nothing", true),
	} {
		if err == nil {
			t.Errorf("%s: no error", what)
		}
	}
	ok(e.SetImage("cover", nil))
	ok(e.SetData("data", nil))
	if got := at(e.Render(4, 5), 0, 0); got.R != 0 {
		t.Errorf("the cover is still there: %v", got)
	}
}

func TestNew(t *testing.T) {
	const fine = `void mainImage(out vec4 c, in vec2 p) { c = vec4(1.0); }`
	for what, l := range map[string][]Layer{
		"none":        nil,
		"name":        {{Name: "2x", Source: fine}},
		"word":        {{Name: "float", Source: fine}},
		"twice":       {{Name: "a", Source: fine}, {Name: "a", Source: fine}},
		"scale":       {{Source: fine, Scale: 2}},
		"no scale":    {{Source: fine, Scale: math.NaN()}},
		"size":        {{Source: fine, Size: image.Pt(-1, 5)}, {Source: fine}},
		"last size":   {{Source: fine, Size: image.Pt(5, 5)}},
		"other types": {{Source: "uniform float a; void mainImage(out vec4 c, in vec2 p) { c = vec4(a); }"}, {Source: "uniform vec2 a; void mainImage(out vec4 c, in vec2 p) { c = a.xyxy; }"}},
	} {
		if _, err := New(l...); err == nil {
			t.Errorf("%s: no error", what)
		}
	}
	_, err := New(Layer{Source: fine}, Layer{Source: "void mainImage(out vec4 c, in vec2 p) {\n  c = vec3(1.0);\n}"})
	m, ok := err.(*Error)
	if !ok || m.Layer != "layer 2" || m.Line != 2 {
		t.Errorf("got %v", err)
	}
}

func TestTime(t *testing.T) {
	e := must(t, Layer{Source: `void mainImage(out vec4 c, in vec2 p) {
		c = vec4(iTime / 10.0, iTimeDelta, float(iFrame) / 255.0, 1.0); }`})
	draw := func() color.RGBA {
		c := gfx.NewSurface(8, 8)
		e.Draw(c, gfx.Rect{W: 8, H: 8})
		return at(e.shown, 0, 0)
	}
	if got := draw(); got != (color.RGBA{0, 0, 0, 255}) {
		t.Errorf("first: %v", got)
	}
	e.Step(time.Second / 5)
	e.Step(time.Second * 4 / 5)
	want := color.RGBA{26, 255, 1, 255}
	if got := draw(); !near(got, want, 1) {
		t.Errorf("after a second: %v", got)
	}
	if got := draw(); !near(got, want, 1) {
		t.Errorf("painted again: %v", got)
	}
}

func TestMouse(t *testing.T) {
	e := must(t, Layer{Source: `void mainImage(out vec4 c, in vec2 p) {
		c = vec4(iMouse.xy / 10.0, iMouse.z > 0.0, iMouse.w > 0.0);
		if (iMouse == vec4(0)) c = vec4(1); else c.b = c.b * 0.5 + c.a * 0.25; }`})
	check := func(what string, r, g, b float64) {
		t.Helper()
		f := func(v float64) uint8 { return uint8(v*255 + 0.5) }
		if got, want := at(e.Render(10, 10), 3, 3), (color.RGBA{f(r), f(g), f(b), 255}); !near(got, want, 1) {
			t.Errorf("%s: %v, not %v", what, got, want)
		}
	}
	e.SetMouse(0.5, 0.5, false)
	check("never down", 1, 1, 1)
	e.SetMouse(0.2, 0.1, true)
	check("pressed", 0.2, 0.9, 0.75)
	e.SetMouse(0.4, 0.2, true)
	check("dragged", 0.4, 0.8, 0.5)
	e.SetMouse(0.9, 0.9, false)
	check("released", 0.4, 0.8, 0)
}

func TestPace(t *testing.T) {
	full := image.Pt(1920, 1080)
	count := func(s image.Point) int { return s.X * s.Y }
	for _, c := range []struct {
		cost float64 // seconds a pixel
		want int
	}{{1e-10, 0}, {8e-9, 2}, {1e-6, usual}, {1e-5, usual + 2}, {1e-3, len(steps) - 1}} {
		var p pace
		var k cost
		for range 200 {
			n := count(p.size(full, count, func(s image.Point) time.Duration { return k.of(count(s)) }))
			k.took(time.Duration(c.cost*float64(n)*1e9), n)
			p.changed = p.changed.Add(-2 * time.Second)
		}
		if p.step != c.want {
			t.Errorf("%v: step %d, not %d", c.cost, p.step, c.want)
		}
	}
}

// A program that suddenly does the most work there can be stops neither the app
// nor, when it is through with it, the effect. Without a limit one frame of
// these takes more than a minute.
func TestTooSlow(t *testing.T) {
	const work = `
uniform bool heavy;
float load(float v) {
	if (heavy) for (int i = 0; i < 60000; i++) v = sin(v) * 1.1 + 0.3;
	return fract(v) * 1e-9;
}`
	const count = `void mainImage(out vec4 c, in vec2 p) { c = texture(count, vec2(0.5)) + 1.0 / 255.0; }`
	const show = `void mainImage(out vec4 c, in vec2 p) { c = texture(count, vec2(0.5)) + load(p.x + texture(more, vec2(0.5)).r); }`
	const more = `void mainImage(out vec4 c, in vec2 p) { c = vec4(load(p.x)); }`
	for name, size := range map[string]image.Point{"that can shrink": {1, 1}, "of a fixed size": {256, 256}} {
		t.Run(name, func(t *testing.T) {
			e := must(t, Layer{Name: "count", Source: count}, Layer{Name: "more", Source: work + more, Size: size}, Layer{Source: work + show})
			s := gfx.NewSurface(640, 360)
			draw := func() int {
				t.Helper()
				e.Step(time.Second / 60)
				start := time.Now()
				e.Draw(s, gfx.Rect{W: 640, H: 360})
				if d := time.Since(start); d > 15*time.Second {
					t.Fatalf("a frame took %v", d)
				}
				return int(at(s, 300, 200).R)
			}
			heavy := func(v float64) {
				if err := e.Set("heavy", v); err != nil {
					t.Fatal(err)
				}
			}
			for i := range 20 {
				e.again = time.Time{} // it rests after a frame in which the machine was busy
				if n := draw(); n != i+1 {
					t.Fatalf("frame %d shows %d", i+1, n)
				}
			}
			heavy(1)
			n := 20
			for range 3 {
				n = draw()
			}
			if fixed := size.X > 1; fixed && (n != 20 || e.again.IsZero()) || n < 20 {
				t.Errorf("%d frames, next try %v", n, e.again)
			}
			heavy(0)
			e.again = time.Time{}
			for range 10 {
				before := n
				if n = draw(); n != before+1 {
					t.Fatalf("%d comes after %d", n, before)
				}
				e.again = time.Time{}
			}
		})
	}
}

func TestDrawPlace(t *testing.T) {
	e := must(t, Layer{Source: `void mainImage(out vec4 c, in vec2 p) { c = vec4(1.0, 0.0, 0.0, 1.0); }`})
	s := gfx.NewSurface(40, 40)
	c := gfx.NewSurfaceFrom(s.Pix, 40, 40, s.Stride)
	c.SetTransform(gfx.Affine{A: 2, D: 2})
	e.Draw(c, gfx.Rect{X: 5, Y: 5, W: 10, H: 5})
	if e.shown.W != 20 || e.shown.H != 10 {
		t.Errorf("drawn at %d by %d", e.shown.W, e.shown.H)
	}
	if got := at(s, 15, 15); got != (color.RGBA{255, 0, 0, 255}) {
		t.Errorf("inside: %v", got)
	}
	if got := at(s, 5, 15); got.R != 0 {
		t.Errorf("outside: %v", got)
	}
	e.Draw(c, gfx.Rect{})
}

// A frame draws with nothing left to collect.
func TestAllocs(t *testing.T) {
	e := must(t, visuals["warp"]...)
	spectrum := make([]float32, 64)
	frame := func() {
		e.Step(time.Second / 60)
		if err := e.SetData("spectrum", spectrum); err != nil {
			t.Fatal(err)
		}
		e.Render(64, 64)
	}
	frame()
	// 23 on one processor, 47 on four, 87 on 32: some for each part of the
	// picture, none for its pixels.
	if n := testing.AllocsPerRun(50, frame); n > 110 {
		t.Errorf("%v allocations a frame", n)
	}
}
