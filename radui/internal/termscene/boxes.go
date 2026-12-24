package termscene

import "git.radon.win/radon/radgo/radui/gfx"

// Box drawing: a terminal makes these characters itself, as a mask of the
// whole cell, so that lines meet from cell to cell. Some masks here are
// all 0 and 255, some have one value in between, and some are the edges
// of curves.

type boxKey struct {
	r    rune
	w, h int
}

// arms gives, for lines from the middle of the cell to its left, right, top
// and bottom, the weights: 0 none, 1 light, 2 heavy.
var arms = map[rune][4]int{
	'─': {1, 1, 0, 0}, '│': {0, 0, 1, 1}, '┌': {0, 1, 0, 1}, '┐': {1, 0, 0, 1},
	'└': {0, 1, 1, 0}, '┘': {1, 0, 1, 0}, '├': {0, 1, 1, 1}, '┤': {1, 0, 1, 1},
	'┬': {1, 1, 0, 1}, '┴': {1, 1, 1, 0}, '┼': {1, 1, 1, 1},
	'━': {2, 2, 0, 0}, '┃': {0, 0, 2, 2}, '┏': {0, 2, 0, 2}, '┓': {2, 0, 0, 2},
	'┗': {0, 2, 2, 0}, '┛': {2, 0, 2, 0}, '╋': {2, 2, 2, 2}, '┿': {2, 2, 1, 1},
}

// curves are the characters made of a path: where it goes in a cell w by h
// with its middle at (mx, my).
var curves = map[rune]func(p *gfx.Path, w, h, mx, my float64){
	'╭': func(p *gfx.Path, w, h, mx, my float64) { p.MoveTo(w, my).QuadTo(mx, my, mx, h) },
	'╮': func(p *gfx.Path, w, h, mx, my float64) { p.MoveTo(0, my).QuadTo(mx, my, mx, h) },
	'╰': func(p *gfx.Path, w, h, mx, my float64) { p.MoveTo(w, my).QuadTo(mx, my, mx, 0) },
	'╯': func(p *gfx.Path, w, h, mx, my float64) { p.MoveTo(0, my).QuadTo(mx, my, mx, 0) },
	'╱': func(p *gfx.Path, w, h, mx, my float64) { p.MoveTo(0, h).LineTo(w, 0) },
	'╲': func(p *gfx.Path, w, h, mx, my float64) { p.MoveTo(0, 0).LineTo(w, h) },
}

// box returns the mask of character r.
func (p *pen) box(r rune) *gfx.Mask {
	key := boxKey{r, p.cw, p.ch}
	m, ok := p.masks[key]
	if !ok {
		m = drawBox(r, p.cw, p.ch, p.thick())
		p.masks[key] = m
	}
	return m
}

func drawBox(r rune, w, h, t int) *gfx.Mask {
	// The masks are drawn on a surface: its alpha is the coverage.
	s := gfx.NewSurface(w, h)
	black := gfx.RGB(0, 0, 0)
	fill := func(x0, y0, x1, y1 int, c gfx.Color) {
		s.FillRect(gfx.Rect{X: float64(x0), Y: float64(y0), W: float64(x1 - x0), H: float64(y1 - y0)}, c)
	}
	x, y := (w-t)/2, (h-t)/2 // of the light lines
	switch a, line := arms[r]; {
	case line:
		for i, weight := range a {
			if weight == 0 {
				continue
			}
			o := 0
			if weight == 2 {
				o = max(1, t/2)
			}
			switch i {
			case 0:
				fill(0, y-o, x+t+o, y+t+o, black)
			case 1:
				fill(x-o, y-o, w, y+t+o, black)
			case 2:
				fill(x-o, 0, x+t+o, y+t+o, black)
			case 3:
				fill(x-o, y-o, x+t+o, h, black)
			}
		}
	case curves[r] != nil:
		path := gfx.NewPath()
		curves[r](path, float64(w), float64(h), float64(x)+float64(t)/2, float64(y)+float64(t)/2)
		s.Stroke(path, gfx.StrokeStyle{Width: float64(t)}, black)
	case r >= '▁' && r <= '█':
		fill(0, h-(int(r-'▀')*h+4)/8, w, h, black)
	case r >= '▉' && r <= '▏':
		fill(0, 0, (int('▐'-r)*w+4)/8, h, black)
	case r >= '░' && r <= '▓':
		fill(0, 0, w, h, gfx.RGBA(0, 0, 0, uint8(64*int(r-'░'+1))))
	case r >= 0x2800 && r <= 0x28ff: // Braille
		for bit := range 8 {
			if (r-0x2800)>>bit&1 == 0 {
				continue
			}
			col, row := bit/3, bit%3
			if bit >= 6 {
				col, row = bit-6, 3
			}
			rad := float64(w) / 7
			s.Fill(gfx.NewPath().Circle(float64(w)*(0.27+0.46*float64(col)), float64(h)*(0.2+0.2*float64(row)), rad), black)
		}
	case r == '\ue0b0': // Powerline's triangles
		s.Fill(gfx.NewPath().MoveTo(0, 0).LineTo(float64(w), float64(h)/2).LineTo(0, float64(h)).Close(), black)
	case r == '\ue0b2':
		s.Fill(gfx.NewPath().MoveTo(float64(w), 0).LineTo(0, float64(h)/2).LineTo(float64(w), float64(h)).Close(), black)
	default:
		panic("termscene: no box character " + string(r))
	}
	m := &gfx.Mask{Pix: make([]uint8, w*h), Stride: w, W: w, H: h}
	for i := range m.Pix {
		m.Pix[i] = s.Pix[i/w*s.Stride+i%w*4+3]
	}
	return m
}

// boxes draws a row of box characters; spaces are left out.
func (p *pen) boxes(x, y int, s string, col gfx.Color) {
	for _, r := range s {
		if r != ' ' {
			p.c.DrawMask(p.box(r), x, y, col)
		}
		x += p.cw
	}
}
