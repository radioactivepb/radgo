package paint

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/hangtest"
	"git.radon.win/radon/radgo/radui/internal/termscene"
)

// What a terminal draws looks as on a Surface: whole, in a second frame
// that finds its glyphs and pictures in the caches, and in parts.
func TestTerminal(t *testing.T) {
	d := open(t)
	limit, few := 2, 0 // 2 is for the shadows
	if !d.Info().Software {
		limit, few = 3, 10 // some cards round differently when they blend
	}
	p := New(d, 64<<20)
	defer func() { p.Close() }()
	parent := t
	scenes, err := termscene.All()
	if err != nil {
		t.Fatal(err)
	}
	for _, sc := range scenes {
		var scene func(t *testing.T)
		scene = func(t *testing.T) {
			defer hangtest.Scene(t, func() {
				// A new device for this scene and those after it.
				p.Close()
				p = New(open(parent), 64<<20)
				scene(t)
			})()
			want := gfx.NewSurface(sc.W, sc.H)
			sc.Draw(want)
			c := newCanvas(t, p, sc.W, sc.H)
			defer c.Close()
			check := func(what string) {
				t.Helper()
				if n, worst := difference(read(t, c), want, limit); n > few {
					t.Errorf("%s: %d pixels, %s", what, n, worst)
				}
			}
			for _, frame := range []string{"first frame", "second frame"} {
				begin(t, c)
				sc.Draw(c)
				end(t, c)
				check(frame)
			}
			begin(t, c)
			c.Clear(gfx.RGB(255, 0, 255))
			const w, h = 211, 97
			for y := 0; y < sc.H; y += h {
				for x := 0; x < sc.W; x += w {
					c.Save()
					c.ClipRect(gfx.Rect{X: float64(x), Y: float64(y), W: w, H: h})
					sc.Draw(c)
					c.Restore()
				}
			}
			end(t, c)
			check("in parts")
		}
		t.Run(sc.Name, scene)
	}
}
