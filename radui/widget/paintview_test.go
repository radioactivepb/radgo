package widget

import (
	"fmt"
	"image"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
)

// workCanvas counts what is drawn.
type workCanvas struct {
	*gfx.Surface
	glyphs, shapes int
}

func (c *workCanvas) DrawMask(m *gfx.Mask, x, y int, p gfx.Paint) {
	c.glyphs++
	c.Surface.DrawMask(m, x, y, p)
}

func (c *workCanvas) Fill(p *gfx.Path, paint gfx.Paint) { c.shapes++; c.Surface.Fill(p, paint) }
func (c *workCanvas) Stroke(p *gfx.Path, s gfx.StrokeStyle, paint gfx.Paint) {
	c.shapes++
	c.Surface.Stroke(p, s, paint)
}

// A part of the window painted alone has the pixels of a full repaint, and
// what widgets with many rows and cells draw for it depends on its size: a
// scroll paints two strips of a few pixels.
func TestPaintOnlyInView(t *testing.T) {
	cell := func(r, c int) string { return fmt.Sprintf("cell %d of row %d and more", c, r) }
	cols := []TableColumn{{Title: "First column", Width: 150}, {Title: "Second", Width: 90}, {Title: "Third one", Width: 200}, {Title: "Fourth", Width: 120}}
	var roots []int
	for i := range 200 {
		roots = append(roots, i)
	}
	kids := func(n int) []int {
		if n < 200 && n%3 == 0 {
			return []int{n + 1000, n + 2000}
		}
		return nil
	}
	label := func(n int) string { return fmt.Sprint("node ", n, " with a name") }
	for name, build := range map[string]func() Widget{
		"list": func() Widget {
			return NewList(500, func(i int) string { return fmt.Sprint("row ", i, " of the list") })
		},
		"rows": func() Widget {
			l := NewList(500, nil)
			l.Row = func(i int, _ Widget) Widget {
				return Row(NewCheckbox("", nil), Grow(NewLabel(fmt.Sprint("row ", i)), 1), NewButton("Open", nil))
			}
			return l
		},
		"table": func() Widget { return NewTable(cols, 500, cell) },
		"tree": func() Widget {
			tr := NewTree(roots, kids, label)
			for _, n := range roots {
				tr.SetExpanded(n, true)
			}
			return tr
		},
		"tree table": func() Widget {
			return NewTreeTable(cols, roots, kids, func(n, c int) string { return fmt.Sprint(label(n), c) })
		},
		"grid": func() Widget { return NewGridView(500, func(i int) string { return fmt.Sprint("tile ", i) }) },
		"code": func() Widget {
			c := NewCodeEditor()
			c.SetText(strings.Repeat("func main() { println(1, 2, 3) }\n", 500))
			return c
		},
	} {
		t.Run(name, func(t *testing.T) {
			for _, scale := range []float64{1, 1.5} {
				w := build()
				host := newTestHost(640, 480)
				host.scale = scale
				r := NewRoot(host, testTheme(t, Light))
				r.SetContent(Column(Grow(w, 1)).WithPadding(Pad(6)))
				r.Layout()
				if s, ok := w.(interface{ Select(int) }); ok {
					s.Select(3)
				}
				r.Layout()
				full := &workCanvas{Surface: gfx.NewSurface(int(640*scale), int(480*scale))}
				r.Paint(full)
				paint := func(part image.Rectangle) *workCanvas {
					c := &workCanvas{Surface: gfx.NewSurface(full.W, full.H)}
					copy(c.Pix, full.Pix)
					c.ClipRect(gfx.Rect{X: float64(part.Min.X), Y: float64(part.Min.Y), W: float64(part.Dx()), H: float64(part.Dy())})
					c.Clear(gfx.RGB(255, 0, 255))
					c.ResetState()
					r.paintRegion(c, gfx.Rect{X: float64(part.Min.X) / scale, Y: float64(part.Min.Y) / scale, W: float64(part.Dx()) / scale, H: float64(part.Dy()) / scale})
					if n, at := diffPixels(c.Surface, full.Surface); n > 0 {
						t.Fatalf("scale %v: %v painted alone: %d pixels differ from a full repaint, first at %s", scale, part, n, at)
					}
					return c
				}
				W, H := full.W, full.H
				rows := paint(image.Rect(0, H/2, W, H/2+6))
				bar := paint(image.Rect(W/2, 0, W/2+6, H))
				if rows.glyphs > full.glyphs/4 {
					t.Errorf("scale %v: a strip 6 pixels high draws %d glyphs, all %d", scale, rows.glyphs, full.glyphs)
				}
				if bar.shapes > 12+full.shapes/4 {
					t.Errorf("scale %v: a strip 6 pixels wide draws %d shapes, all %d", scale, bar.shapes, full.shapes)
				}
				if strings.Contains(name, "table") && bar.glyphs > full.glyphs/2 {
					t.Errorf("scale %v: a strip 6 pixels wide draws %d glyphs, all %d", scale, bar.glyphs, full.glyphs)
				}
				rnd := rand.New(rand.NewPCG(3, 4))
				for range 25 {
					x, y := rnd.IntN(W-1), rnd.IntN(H-1)
					paint(image.Rect(x, y, x+1+rnd.IntN(W-x), y+1+rnd.IntN(H-y)))
				}
			}
		})
	}
}

// What a frame copies from the last one is all that the older buffer lacks,
// without the parts that are drawn over.
func TestCatchUp(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	const size = 84
	for range 2000 {
		scale := []float64{1, 1.5, 2}[r.IntN(3)]
		rects := func(n int) (out region) {
			for range r.IntN(n + 1) {
				x, y := float64(r.IntN(30)), float64(r.IntN(30))
				out = append(out, gfx.Rect{X: x, Y: y, W: float64(1 + r.IntN(10)), H: float64(1 + r.IntN(10))})
			}
			return
		}
		copies, paint := rects(3), rects(3)
		var blits []blit
		for range r.IntN(3) {
			blits = append(blits, blit{dx: r.IntN(40), dy: r.IntN(40), w: r.IntN(20), h: r.IntN(20)})
		}
		var need, over, got [size][size]int
		for y := range size {
			for x := range size {
				// The pixel's box in logical units.
				x0, y0, x1, y1 := float64(x)/scale, float64(y)/scale, float64(x+1)/scale, float64(y+1)/scale
				for _, c := range copies {
					if x1 > c.X+1e-5 && x0 < c.X+c.W-1e-5 && y1 > c.Y+1e-5 && y0 < c.Y+c.H-1e-5 {
						need[y][x] = 1
					}
				}
				for _, c := range paint {
					if x0 >= c.X-1e-5 && x1 <= c.X+c.W+1e-5 && y0 >= c.Y-1e-5 && y1 <= c.Y+c.H+1e-5 {
						over[y][x] = 1
					}
				}
				for _, b := range blits {
					if (image.Point{X: x, Y: y}).In(image.Rect(b.dx, b.dy, b.dx+b.w, b.dy+b.h)) {
						over[y][x] = 1
					}
				}
			}
		}
		for _, c := range catchUp(copies, paint, blits, scale) {
			for y := c.Min.Y; y < c.Max.Y; y++ {
				for x := c.Min.X; x < c.Max.X; x++ {
					got[y][x] = 1
				}
			}
		}
		for y := range size {
			for x := range size {
				if want := need[y][x] &^ over[y][x]; got[y][x] != want {
					t.Fatalf("scale %v, copies %v, paint %v, blits %v: pixel %d,%d copied: %d, want %d", scale, copies, paint, blits, x, y, got[y][x], want)
				}
			}
		}
	}
}

// A tree draws a label as it is now, though it keeps what it laid out.
func TestTreeLabelsChange(t *testing.T) {
	name := "before"
	tr := NewTree([]int{1}, func(int) []int { return nil }, func(int) string { return name })
	r, _ := newTestRoot(t, 200, 100, tr)
	pic := func() *gfx.Surface { s := gfx.NewSurface(200, 100); r.Paint(s); return s }
	a := pic()
	name = "afterwards"
	b := pic()
	if n, _ := diffPixels(a, b); n == 0 {
		t.Error("the new label isn't drawn")
	}
	tr.Invalidate()
	r.SetTheme(testTheme(t, Dark))
	r.SetTheme(testTheme(t, Light))
	if n, at := diffPixels(pic(), b); n > 0 {
		t.Error("another theme and back changes", n, "pixels at", at)
	}
	lay := tr.labelLayout(r.Theme().Body(), 0, "x", tr.labels[0].opt)
	if tr.labelLayout(r.Theme().Body(), 0, "x", tr.labels[0].opt) != lay {
		t.Error("the same label is laid out again")
	}
}

// slowStyler takes its time for a line.
type slowStyler struct {
	LazyStyler
	lines int
}

func (s *slowStyler) Advance(n int) bool {
	s.lines += n
	for end := time.Now().Add(time.Duration(n) * 100 * time.Microsecond); time.Now().Before(end); {
	}
	return false
}

// A step of styling between frames ends in time for the next frame.
func TestIdleStylingStops(t *testing.T) {
	s := &slowStyler{}
	advanceIdle(s)
	if s.lines == 0 || s.lines > 30 {
		t.Errorf("a step of %v styles %d lines of 0.1 ms", lazyIdleTime, s.lines)
	}
}
