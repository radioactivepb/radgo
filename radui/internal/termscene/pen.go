package termscene

import (
	"math"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
)

// The colours of the scenes: a dark theme and its 16 ANSI colours.
var (
	background = gfx.RGB(0x1d, 0x1f, 0x21)
	foreground = gfx.RGB(0xc5, 0xc8, 0xc6)
	ansi       = [16]gfx.Color{
		gfx.RGB(0x28, 0x2a, 0x2e), gfx.RGB(0xa5, 0x42, 0x42), gfx.RGB(0x8c, 0x94, 0x40), gfx.RGB(0xde, 0x93, 0x5f),
		gfx.RGB(0x5f, 0x81, 0x9d), gfx.RGB(0x85, 0x67, 0x8f), gfx.RGB(0x5e, 0x8d, 0x87), gfx.RGB(0x70, 0x78, 0x80),
		gfx.RGB(0x37, 0x3b, 0x41), gfx.RGB(0xcc, 0x66, 0x66), gfx.RGB(0xb5, 0xbd, 0x68), gfx.RGB(0xf0, 0xc6, 0x74),
		gfx.RGB(0x81, 0xa2, 0xbe), gfx.RGB(0xb2, 0x94, 0xbb), gfx.RGB(0x8a, 0xbe, 0xb7), gfx.RGB(0xff, 0xff, 0xff),
	}
)

// pen draws on a canvas in cells of a terminal grid and in pixels.
type pen struct {
	*kit
	c        gfx.Canvas
	w, h     int     // the canvas, in pixels
	scale    float64 // pixels per logical pixel
	cw, ch   int     // a cell, in pixels
	baseline int     // from a cell's top, in pixels
	size     float64 // of the text, in pixels per em
	mono, ui *text.Face
}

func newPen(k *kit, c gfx.Canvas, w, h int, scale float64) *pen {
	p := &pen{kit: k, c: c, w: w, h: h, scale: scale, size: 13 * scale}
	p.mono = text.NewFace(p.size, k.mono...)
	p.ui = text.NewFace(p.size, k.ui...)
	m := p.mono.Metrics()
	p.cw = int(math.Round(p.mono.Advance("M")))
	p.ch = int(math.Ceil(m.Ascent) + math.Ceil(m.Descent))
	p.baseline = int(math.Ceil(m.Ascent))
	return p
}

// px is v logical pixels in whole pixels.
func (p *pen) px(v float64) int { return int(math.Round(v * p.scale)) }

// rect fills whole pixels.
func (p *pen) rect(x, y, w, h int, paint gfx.Paint) {
	p.c.FillRect(gfx.Rect{X: float64(x), Y: float64(y), W: float64(w), H: float64(h)}, paint)
}

// replace gives whole pixels the colour col, replacing what is there. (A
// FillRect with blend mode Src would also clear the rest of the clip.)
func (p *pen) replace(x, y, w, h int, col gfx.Color) {
	p.c.Save()
	p.c.ClipRect(gfx.Rect{X: float64(x), Y: float64(y), W: float64(w), H: float64(h)})
	p.c.Clear(col)
	p.c.Restore()
}

// cells draws s one character a cell, its first cell at pixel (x, y), as a
// terminal does: each glyph at a whole pixel.
func (p *pen) cells(x, y int, s string, col gfx.Color) {
	for _, r := range s {
		if r != ' ' {
			p.text.DrawRun(p.c, p.mono.Shape(string(r), false), float64(x), float64(y+p.baseline), col)
		}
		x += p.cw
	}
}

// label draws s in the proportional font with its line's top at y.
func (p *pen) label(x, y int, s string, col gfx.Color) {
	p.text.DrawString(p.c, p.ui, s, float64(x), float64(y+p.baseline), col)
}

// thick is the thickness of a rule.
func (p *pen) thick() int { return max(1, p.px(1)) }

// Kinds of underline.
const (
	single = iota
	double
	curly
	dotted
	dashed
	kinds
)

// underline draws a line of a kind under n cells.
func (p *pen) underline(x, y, n, kind int, col gfx.Color) {
	t, w := p.thick(), n*p.cw
	y += p.baseline + t
	switch kind {
	case single:
		p.rect(x, y, w, t, col)
	case double:
		p.rect(x, y, w, t, col)
		p.rect(x, y+2*t, w, t, col)
	case curly:
		half, amp := float64(p.cw)/2, float64(t)*1.5
		path := gfx.NewPath().MoveTo(float64(x), float64(y)+amp)
		for i := range 2 * n {
			x0 := float64(x) + float64(i)*half
			path.QuadTo(x0+half/2, float64(y)+amp+amp*float64(1-2*(i%2))*2, x0+half, float64(y)+amp)
		}
		p.c.Stroke(path, gfx.StrokeStyle{Width: float64(t)}, col)
	case dotted:
		for i := 0; i < w; i += 2 * t {
			p.rect(x+i, y, min(t, w-i), t, col)
		}
	case dashed:
		mid := float64(y) + float64(t)/2
		path := gfx.NewPath().MoveTo(float64(x), mid).LineTo(float64(x+w), mid)
		p.c.Stroke(path, gfx.StrokeStyle{Width: float64(t), Dash: []float64{4 * p.scale, 2.5 * p.scale}}, col)
	}
}
