package terminal

import (
	"image"
	"math"

	"git.radon.win/radon/radgo/radui/gfx"
)

// Box drawing, block elements, Braille patterns and the Powerline
// separators are drawn here rather than by the font, to the exact cell in
// device pixels: a font's glyphs are made for its own line height and
// placed at fractions of a pixel, so lines would not meet across cells
// and rows. Each is a coverage mask of the whole cell, drawn in the
// cell's text colour like a glyph, so styles, the selection and the
// cursor apply to it as to any other character.

// drawsBox reports whether r is a character this file draws.
func drawsBox(r rune) bool {
	return r >= 0x2500 && r <= 0x259f || r >= 0x2800 && r <= 0x28ff || r >= 0xe0b0 && r <= 0xe0b3
}

// boxKey keys the cache of masks: a character in a cell of w by h pixels.
type boxKey struct {
	r    rune
	w, h int
}

// boxMask returns the mask of box character r for a cell w by h device
// pixels. Masks are made once for a cell size, of which a row has one of a few;
// there are at most a few hundred characters.
func (c *core) boxMask(r rune, w, h int) *gfx.Mask {
	k := boxKey{r, w, h}
	m, ok := c.boxes[k]
	if !ok {
		m = drawBox(r, w, h, lineThick(h))
		c.boxes[k] = m
	}
	return m
}

// lineThick is the thickness of underlines and light box lines in a cell
// h device pixels high.
func lineThick(h int) int { return max(1, int(math.Round(float64(h)/16))) }

// box is a cell being drawn: its coverage, size and light line
// thickness, in device pixels.
type box struct {
	m       *gfx.Mask
	w, h, t int
}

// drawBox draws box character r in a cell of w by h device pixels with
// light lines t thick.
func drawBox(r rune, w, h, t int) *gfx.Mask {
	b := &box{m: &gfx.Mask{Pix: make([]uint8, w*h), Stride: w, W: w, H: h}, w: w, h: h, t: t}
	switch {
	case r < 0x2580:
		b.lines(r)
	case r < 0x25a0:
		b.block(r)
	case r >= 0x2800 && r < 0x2900:
		b.braille(int(r - 0x2800))
	default:
		b.powerline(r)
	}
	return b.m
}

// set gives the pixels from (x0, y0) to (x1, y1) the coverage v.
func (b *box) set(x0, y0, x1, y1 int, v uint8) {
	x0, y0, x1, y1 = max(x0, 0), max(y0, 0), min(x1, b.w), min(y1, b.h)
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			b.m.Pix[y*b.w+x] = v
		}
	}
}

// fill covers the pixels from (x0, y0) to (x1, y1).
func (b *box) fill(x0, y0, x1, y1 int) { b.set(x0, y0, x1, y1, 255) }

// path covers the inside of p, with anti-aliased edges.
func (b *box) path(p *gfx.Path) {
	m := gfx.RasterizeMaskClip(p, gfx.Identity, 0.05, image.Rect(0, 0, b.w, b.h))
	if m == nil {
		return
	}
	for y := range m.H {
		for x := range m.W {
			at := (m.Y+y)*b.w + m.X + x
			b.m.Pix[at] = max(b.m.Pix[at], m.Pix[y*m.Stride+x])
		}
	}
}

// Line weights in boxArms.
const (
	armNone = iota
	armLight
	armHeavy
	armDouble
)

// boxArms holds, for each character from U+2500 to U+257F, the weights of
// the lines from the cell's middle to its left, right, top and bottom
// edge: 0 none, 1 light, 2 heavy, 3 double. Characters that are not made
// of such lines (dashes, arcs, diagonals) are 0000. Taken from the
// characters' Unicode names.
const boxArms = "" +
	"1100 2200 0011 0022 0000 0000 0000 0000 " + // U+2500 ─━│┃┄┅┆┇
	"0000 0000 0000 0000 0101 0201 0102 0202 " + // U+2508 ┈┉┊┋┌┍┎┏
	"1001 2001 1002 2002 0110 0210 0120 0220 " + // U+2510 ┐┑┒┓└┕┖┗
	"1010 2010 1020 2020 0111 0211 0121 0112 " + // U+2518 ┘┙┚┛├┝┞┟
	"0122 0221 0212 0222 1011 2011 1021 1012 " + // U+2520 ┠┡┢┣┤┥┦┧
	"1022 2021 2012 2022 1101 2101 1201 2201 " + // U+2528 ┨┩┪┫┬┭┮┯
	"1102 2102 1202 2202 1110 2110 1210 2210 " + // U+2530 ┰┱┲┳┴┵┶┷
	"1120 2120 1220 2220 1111 2111 1211 2211 " + // U+2538 ┸┹┺┻┼┽┾┿
	"1121 1112 1122 2121 1221 2112 1212 2221 " + // U+2540 ╀╁╂╃╄╅╆╇
	"2212 2122 1222 2222 0000 0000 0000 0000 " + // U+2548 ╈╉╊╋╌╍╎╏
	"3300 0033 0301 0103 0303 3001 1003 3003 " + // U+2550 ═║╒╓╔╕╖╗
	"0310 0130 0330 3010 1030 3030 0311 0133 " + // U+2558 ╘╙╚╛╜╝╞╟
	"0333 3011 1033 3033 3301 1103 3303 3310 " + // U+2560 ╠╡╢╣╤╥╦╧
	"1130 3330 3311 1133 3333 0000 0000 0000 " + // U+2568 ╨╩╪╫╬╭╮╯
	"0000 0000 0000 0000 1000 0010 0100 0001 " + // U+2570 ╰╱╲╳╴╵╶╷
	"2000 0020 0200 0002 1200 0012 2100 0021 " // U+2578 ╸╹╺╻╼╽╾╿

// lines draws a character from U+2500 to U+257F.
func (b *box) lines(r rune) {
	heavy := int(r) & 1 // in the dashes, the odd ones are heavy
	switch {
	case r >= 0x2504 && r <= 0x250b:
		n := 3
		if r >= 0x2508 {
			n = 4
		}
		b.dashes(n, r&2 != 0, heavy)
	case r >= 0x254c && r <= 0x254f:
		b.dashes(2, r&2 != 0, heavy)
	case r >= 0x256d && r <= 0x2570:
		b.arc(r)
	case r >= 0x2571 && r <= 0x2573:
		w, h := float64(b.w), float64(b.h)
		// Half the horizontal width of a line t thick.
		d := float64(b.t) * math.Hypot(w, h) / h / 2
		if r != 0x2572 { // from the top right to the bottom left
			b.path(new(gfx.Path).MoveTo(w-d, 0).LineTo(w+d, 0).LineTo(d, h).LineTo(-d, h).Close())
		}
		if r != 0x2571 {
			b.path(new(gfx.Path).MoveTo(-d, 0).LineTo(d, 0).LineTo(w+d, h).LineTo(w-d, h).Close())
		}
	default:
		a := boxArms[5*int(r-0x2500):]
		b.arms(int(a[0]-'0'), int(a[1]-'0'), int(a[2]-'0'), int(a[3]-'0'))
	}
}

// thick is how thick a line of a weight is; a double line is two light
// ones as far apart as they are thick.
func (b *box) thick(weight int) int {
	switch weight {
	case armNone:
		return 0
	case armHeavy:
		return 2 * b.t
	case armDouble:
		return 3 * b.t
	}
	return b.t
}

// mid returns the edges of a line t thick in the middle of size pixels.
func mid(size, t int) (int, int) {
	a := (size - t) / 2
	return a, a + t
}

// arms draws the lines to the left, right, top and bottom edge with the
// weights given. A line runs on through the ones it meets, so corners are
// closed; then the gap of the double lines is cut out again.
func (b *box) arms(l, r, u, d int) {
	t := b.t
	// Where the lines across are: without any, a line ends in the middle
	// as a light one there would.
	vx0, vx1 := mid(b.w, max(t, b.thick(u), b.thick(d)))
	hy0, hy1 := mid(b.h, max(t, b.thick(l), b.thick(r)))
	horiz := func(weight, x0, x1 int) {
		if weight != armNone {
			y0, y1 := mid(b.h, b.thick(weight))
			b.fill(x0, y0, x1, y1)
		}
	}
	vert := func(weight, y0, y1 int) {
		if weight != armNone {
			x0, x1 := mid(b.w, b.thick(weight))
			b.fill(x0, y0, x1, y1)
		}
	}
	horiz(l, 0, vx1)
	horiz(r, vx0, b.w)
	vert(u, 0, hy1)
	vert(d, hy0, b.h)
	// The gaps. One that meets a double line across joins its gap; one
	// that meets a single line stops there, except that a line which only
	// touches from one side does not cut the gap going past it.
	gap := func(a0, a1, c0, c1, size, m0, m1 int, clear func(p0, p1 int)) {
		// a0, a1 are the two arms with a gap, c0, c1 those across, and
		// m0, m1 the edges of the lines across.
		if c0 == armDouble || c1 == armDouble {
			m0, m1 = m0+t, m1-t // to the gap across
			m0, m1 = m1, m0
		} else if a0 == armDouble && a1 == armDouble && (c0 == armNone || c1 == armNone) {
			m0, m1 = m1, m0
		}
		if a0 == armDouble {
			clear(0, m0)
		}
		if a1 == armDouble {
			clear(m1, size)
		}
	}
	gy0, gy1 := mid(b.h, t)
	gap(l, r, u, d, b.w, vx0, vx1, func(p0, p1 int) { b.set(p0, gy0, p1, gy1, 0) })
	gx0, gx1 := mid(b.w, t)
	gap(u, d, l, r, b.h, hy0, hy1, func(p0, p1 int) { b.set(gx0, p0, gx1, p1, 0) })
}

// dashes draws n dashes across the cell, with half a gap at each end so
// that a row of them is even.
func (b *box) dashes(n int, vertical bool, heavy int) {
	t, size := b.t*(1+heavy), b.w
	if vertical {
		size = b.h
	}
	gap := max(1, int(math.Round(float64(size)/float64(3*n))))
	for i := range n {
		a, e := size*i/n, size*(i+1)/n
		if e-a < 2 {
			gap = 0 // no room: a solid line
		}
		a += gap / 2
		e -= gap - gap/2
		if vertical {
			x0, x1 := mid(b.w, t)
			b.fill(x0, a, x1, e)
		} else {
			y0, y1 := mid(b.h, t)
			b.fill(a, y0, e, y1)
		}
	}
}

// arc draws the rounded corners U+256D to U+2570: a quarter circle that
// meets light lines at two edges, with straight ends where the cell is
// longer than the circle.
func (b *box) arc(r rune) {
	x0, x1 := mid(b.w, b.t)
	y0, y1 := mid(b.h, b.t)
	right := r == 0x256d || r == 0x2570
	down := r == 0x256d || r == 0x256e
	// The circle's centre is rad from the lines' middle.
	cx, cy := float64(x0+x1)/2, float64(y0+y1)/2
	spaceX, spaceY := b.w-x1, b.h-y1
	if !right {
		spaceX = x0
	}
	if !down {
		spaceY = y0
	}
	// The inner radius. A pixel at each edge stays straight, so that the
	// line there is as solid as its neighbour's.
	in := float64(max(0, min(spaceX, spaceY)-1))
	out := in + float64(b.t)
	var start float64
	ex, ey := x1+int(in), y1+int(in) // where the straight ends start
	switch {
	case right && down:
		start = math.Pi
	case !right && down:
		start = -math.Pi / 2
		ex = x0 - int(in)
	case !right && !down:
		start = 0
		ex, ey = x0-int(in), y0-int(in)
	default:
		start = math.Pi / 2
		ey = y0 - int(in)
	}
	rad := in + float64(b.t)/2
	if right {
		cx += rad
		b.fill(ex, y0, b.w, y1)
	} else {
		cx -= rad
		b.fill(0, y0, ex, y1)
	}
	if down {
		cy += rad
		b.fill(x0, ey, x1, b.h)
	} else {
		cy -= rad
		b.fill(x0, 0, x1, ey)
	}
	b.path(new(gfx.Path).Arc(cx, cy, out, start, start+math.Pi/2).
		Arc(cx, cy, in, start+math.Pi/2, start).Close())
}

// part is n eighths of size, rounded, and at least a pixel.
func part(size, n int) int { return max(1, (size*n+4)/8) }

// block draws a character from U+2580 to U+259F. Halves, eighths and
// quadrants that complete each other share an edge, so together they
// cover the cell exactly.
func (b *box) block(r rune) {
	w, h := b.w, b.h
	mx, my := part(w, 4), h-part(h, 4)
	switch {
	case r == 0x2580: // upper half
		b.fill(0, 0, w, my)
	case r <= 0x2588: // lower eighths, to the full block
		b.fill(0, h-part(h, int(r-0x2580)), w, h)
	case r <= 0x258f: // left eighths, seven to one
		b.fill(0, 0, part(w, int(0x2590-r)), h)
	case r == 0x2590: // right half
		b.fill(mx, 0, w, h)
	case r <= 0x2593: // shades: 25, 50 and 75 percent, without a pattern
		b.set(0, 0, w, h, uint8(64*(r-0x2590)))
	case r == 0x2594: // upper eighth
		b.fill(0, 0, w, max(1, h-part(h, 7)))
	case r == 0x2595: // right eighth
		b.fill(min(w-1, part(w, 7)), 0, w, h)
	default: // quadrants: bits for upper left, upper right, lower left, lower right
		q := [...]uint8{4, 8, 1, 1 | 4 | 8, 1 | 8, 1 | 2 | 4, 1 | 2 | 8, 2, 2 | 4, 2 | 4 | 8}[r-0x2596]
		for i, x := range [4][4]int{{0, 0, mx, my}, {mx, 0, w, my}, {0, my, mx, h}, {mx, my, w, h}} {
			if q&(1<<i) != 0 {
				b.fill(x[0], x[1], x[2], x[3])
			}
		}
	}
}

// braille draws a Braille pattern: two columns of four dots, dot k+1 for
// bit k. The dots are spaced evenly from cell to cell.
func (b *box) braille(bits int) {
	d := max(1, int(math.Round(math.Min(float64(b.w)/4, float64(b.h)/8)*1.1)))
	for k := range 8 {
		if bits&(1<<k) == 0 {
			continue
		}
		col, row := k/3, k%3
		if k >= 6 {
			col, row = k-6, 3
		}
		x := (b.w*(2*col+1)/2 - d) / 2
		y := (b.h*(2*row+1)/4 - d) / 2
		if d < 4 {
			b.fill(x, y, x+d, y+d) // too small to be round
			continue
		}
		rad := float64(d) / 2
		b.path(new(gfx.Path).Circle(float64(x)+rad, float64(y)+rad, rad))
	}
}

// powerline draws the separators U+E0B0 to U+E0B3: a solid triangle and
// an arrow line pointing right, then the same pointing left.
func (b *box) powerline(r rune) {
	w, h := float64(b.w), float64(b.h)
	var p gfx.Path
	if r&1 == 0 {
		p.MoveTo(0, 0).LineTo(w, h/2).LineTo(0, h).Close()
	} else {
		// The horizontal width of a slanted line t thick.
		d := float64(b.t) * math.Hypot(w, h/2) / (h / 2)
		p.MoveTo(0, 0).LineTo(w, h/2).LineTo(0, h).LineTo(-d, h).LineTo(w-d, h/2).LineTo(-d, 0).Close()
	}
	if r >= 0xe0b2 {
		p.Transform(gfx.Affine{A: -1, D: 1, E: w})
	}
	b.path(&p)
}
