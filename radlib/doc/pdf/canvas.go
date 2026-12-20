package pdf

import (
	"bytes"
	"image/color"
	"math"
	"strconv"
)

// Canvas draws on one page. Coordinates are in points from the page's
// top-left corner, x to the right and y down. Paths are built with
// MoveTo, LineTo, CurveTo, Rect and the like, then painted with Fill,
// Stroke or used with Clip. Save and Restore bracket changes to colours,
// line style, transforms and clipping. A Canvas belongs to its Writer and
// is not safe for concurrent use. Drawing methods return no error: a
// failure to write is kept by the Writer and returned by Close.
type Canvas struct {
	w          *Writer
	ref        Ref
	index      int
	size       Size
	buf        bytes.Buffer
	done       bool // content written; drawing does nothing
	contentRef Ref

	fontRes map[Name]Ref
	xobjRes map[Name]Ref
	gsRes   map[Name]Dict
	annots  []annot

	alpha [2]float64   // current fill and stroke alpha
	stack [][2]float64 // alpha saved by Save
}

func newCanvas(w *Writer, size Size) *Canvas {
	c := &Canvas{w: w, size: size, fontRes: map[Name]Ref{}, xobjRes: map[Name]Ref{}, gsRes: map[Name]Dict{}, alpha: [2]float64{1, 1}}
	// Flip to a top-left origin with y down.
	c.op("1 0 0 -1 0 " + num(size.Height) + " cm")
	return c
}

// Size returns the page size.
func (c *Canvas) Size() Size { return c.size }

// PageIndex returns the page's position in the document, from 0.
func (c *Canvas) PageIndex() int { return c.index }

// Finish writes the page's drawing out now, to save memory in long
// documents; drawing on the page afterwards does nothing. Links on the
// page and links and outline entries that lead to it still work. Pages
// that are not finished are written at Close.
func (c *Canvas) Finish() {
	if !c.done && c.w != nil && !c.w.closed {
		c.w.writeContent(c)
	}
}

func (c *Canvas) op(s string) {
	if c.done {
		return // the page was finished; drawing on it does nothing
	}
	c.buf.WriteString(s)
	c.buf.WriteByte('\n')
}

// num formats a number compactly.
func num(v float64) string {
	if math.IsNaN(v) {
		return "0"
	}
	v = max(-1e7, min(1e7, v)) // far beyond any page; keeps readers' number limits
	if v == math.Trunc(v) && math.Abs(v) < 1e15 {
		return strconv.FormatInt(int64(v), 10)
	}
	s := strconv.FormatFloat(v, 'f', 4, 64)
	for s[len(s)-1] == '0' {
		s = s[:len(s)-1]
	}
	if s[len(s)-1] == '.' {
		s = s[:len(s)-1]
	}
	if s == "-0" {
		return "0"
	}
	return s
}

func fnums(vs ...float64) string {
	var b []byte
	for i, v := range vs {
		if i > 0 {
			b = append(b, ' ')
		}
		b = append(b, num(v)...)
	}
	return string(b)
}

// Save pushes the graphics state: colours, line style, transform, clip.
func (c *Canvas) Save() {
	c.stack = append(c.stack, c.alpha)
	c.op("q")
}

// Restore pops the graphics state pushed by the matching Save.
func (c *Canvas) Restore() {
	if n := len(c.stack); n > 0 {
		c.alpha = c.stack[n-1]
		c.stack = c.stack[:n-1]
	}
	c.op("Q")
}

// Transform multiplies the current transform by m (a, b, c, d, e, f as in
// x' = a*x + c*y + e, y' = b*x + d*y + f).
func (c *Canvas) Transform(m Matrix) { c.op(fnums(m[:]...) + " cm") }

// Translate moves the origin.
func (c *Canvas) Translate(x, y float64) { c.Transform(Matrix{1, 0, 0, 1, x, y}) }

// Scale scales the axes.
func (c *Canvas) Scale(sx, sy float64) { c.Transform(Matrix{sx, 0, 0, sy, 0, 0}) }

// Rotate turns the axes clockwise by the angle in radians (clockwise
// because y points down).
func (c *Canvas) Rotate(rad float64) {
	s, co := math.Sincos(rad)
	c.Transform(Matrix{co, s, -s, co, 0, 0})
}

// colorOps returns the operator setting a colour, and its alpha.
func colorOps(col color.Color, stroke bool) (string, float64) {
	r, g, b, a := col.RGBA()
	if a == 0 {
		op := " rg"
		if stroke {
			op = " RG"
		}
		return "0 0 0" + op, 0
	}
	// Un-premultiply.
	fr, fg, fb := float64(r)/float64(a), float64(g)/float64(a), float64(b)/float64(a)
	alpha := float64(a) / 0xFFFF
	round := func(v float64) float64 { return math.Round(v*1000) / 1000 }
	if fr == fg && fg == fb {
		op := " g"
		if stroke {
			op = " G"
		}
		return num(round(fr)) + op, alpha
	}
	op := " rg"
	if stroke {
		op = " RG"
	}
	return fnums(round(fr), round(fg), round(fb)) + op, alpha
}

// SetFillColor sets the colour that Fill and text use. A translucent
// colour paints with its alpha.
func (c *Canvas) SetFillColor(col color.Color) {
	s, a := colorOps(col, false)
	c.op(s)
	c.setAlpha(a, false)
}

// SetStrokeColor sets the colour that Stroke uses.
func (c *Canvas) SetStrokeColor(col color.Color) {
	s, a := colorOps(col, true)
	c.op(s)
	c.setAlpha(a, true)
}

// setAlpha selects an ExtGState for the alpha (1 when opaque).
func (c *Canvas) setAlpha(a float64, stroke bool) {
	a = math.Round(a*1000) / 1000
	i := 0
	if stroke {
		i = 1
	}
	if c.alpha[i] == a {
		return
	}
	c.alpha[i] = a
	key := [2]float64{a, float64(i)}
	name, ok := c.w.alphas[key]
	if !ok {
		name = Name("GA" + strconv.Itoa(len(c.w.alphas)))
		c.w.alphas[key] = name
	}
	if _, ok := c.gsRes[name]; !ok {
		d := Dict{"Type": Name("ExtGState")}
		if stroke {
			d["CA"] = a
		} else {
			d["ca"] = a
		}
		c.gsRes[name] = d
	}
	c.op(Format(name) + " gs")
}

// SetLineWidth sets the stroke width in points.
func (c *Canvas) SetLineWidth(w float64) { c.op(num(w) + " w") }

// LineCap is how stroke ends are drawn.
type LineCap int

// Line caps.
const (
	ButtCap LineCap = iota
	RoundCap
	SquareCap
)

// LineJoin is how stroke corners are drawn.
type LineJoin int

// Line joins.
const (
	MiterJoin LineJoin = iota
	RoundJoin
	BevelJoin
)

// SetLineCap sets the stroke end style.
func (c *Canvas) SetLineCap(cap LineCap) { c.op(strconv.Itoa(int(cap)) + " J") }

// SetLineJoin sets the stroke corner style.
func (c *Canvas) SetLineJoin(j LineJoin) { c.op(strconv.Itoa(int(j)) + " j") }

// SetMiterLimit sets the miter limit.
func (c *Canvas) SetMiterLimit(m float64) { c.op(num(m) + " M") }

// SetDash sets a dash pattern of alternating on and off lengths; none
// gives solid lines.
func (c *Canvas) SetDash(phase float64, pattern ...float64) {
	c.op("[" + fnums(pattern...) + "] " + num(phase) + " d")
}

// MoveTo starts a new subpath.
func (c *Canvas) MoveTo(x, y float64) { c.op(fnums(x, y) + " m") }

// LineTo adds a straight segment.
func (c *Canvas) LineTo(x, y float64) { c.op(fnums(x, y) + " l") }

// CurveTo adds a cubic Bézier segment.
func (c *Canvas) CurveTo(x1, y1, x2, y2, x3, y3 float64) {
	c.op(fnums(x1, y1, x2, y2, x3, y3) + " c")
}

// ClosePath closes the current subpath.
func (c *Canvas) ClosePath() { c.op("h") }

// Rect adds a rectangle.
func (c *Canvas) Rect(x, y, w, h float64) { c.op(fnums(x, y, w, h) + " re") }

// kappa places cubic control points to approximate a quarter circle.
const kappa = 0.5522847498

// RoundedRect adds a rectangle with corners of radius r.
func (c *Canvas) RoundedRect(x, y, w, h, r float64) {
	r = math.Max(0, math.Min(r, math.Min(math.Abs(w), math.Abs(h))/2))
	if r == 0 {
		c.Rect(x, y, w, h)
		return
	}
	k := r * (1 - kappa)
	c.MoveTo(x+r, y)
	c.LineTo(x+w-r, y)
	c.CurveTo(x+w-k, y, x+w, y+k, x+w, y+r)
	c.LineTo(x+w, y+h-r)
	c.CurveTo(x+w, y+h-k, x+w-k, y+h, x+w-r, y+h)
	c.LineTo(x+r, y+h)
	c.CurveTo(x+k, y+h, x, y+h-k, x, y+h-r)
	c.LineTo(x, y+r)
	c.CurveTo(x, y+k, x+k, y, x+r, y)
	c.ClosePath()
}

// Ellipse adds an ellipse centred at (cx, cy); Ellipse(cx, cy, r, r) is a
// circle.
func (c *Canvas) Ellipse(cx, cy, rx, ry float64) {
	kx, ky := rx*kappa, ry*kappa
	c.MoveTo(cx+rx, cy)
	c.CurveTo(cx+rx, cy+ky, cx+kx, cy+ry, cx, cy+ry)
	c.CurveTo(cx-kx, cy+ry, cx-rx, cy+ky, cx-rx, cy)
	c.CurveTo(cx-rx, cy-ky, cx-kx, cy-ry, cx, cy-ry)
	c.CurveTo(cx+kx, cy-ry, cx+rx, cy-ky, cx+rx, cy)
	c.ClosePath()
}

// Fill fills the path with the nonzero winding rule and clears it.
func (c *Canvas) Fill() { c.op("f") }

// FillEvenOdd fills the path with the even-odd rule.
func (c *Canvas) FillEvenOdd() { c.op("f*") }

// Stroke strokes the path.
func (c *Canvas) Stroke() { c.op("S") }

// FillStroke fills, then strokes the path.
func (c *Canvas) FillStroke() { c.op("B") }

// Clip intersects the clipping region with the path (nonzero rule) and
// clears the path. Bracket it with Save and Restore.
func (c *Canvas) Clip() { c.op("W n") }

// ClipEvenOdd is Clip with the even-odd rule.
func (c *Canvas) ClipEvenOdd() { c.op("W* n") }

// DrawImage draws an image into the rectangle with top-left corner (x, y).
func (c *Canvas) DrawImage(img *Image, x, y, w, h float64) {
	if img == nil || img.w != c.w {
		return
	}
	name := Name("Im" + strconv.Itoa(img.index))
	c.xobjRes[name] = img.ref
	c.op("q " + fnums(w, 0, 0, -h, x, y+h) + " cm " + Format(name) + " Do Q")
}

// annot is a link annotation waiting for its page to be written.
type annot struct {
	rect Rect // in canvas coordinates
	uri  string
	dest *Dest
	page *Canvas
}

func (a annot) dict(w *Writer) Dict {
	h := a.page.size.Height
	d := Dict{
		"Type":    Name("Annot"),
		"Subtype": Name("Link"),
		"Rect":    Array{a.rect.X0, h - a.rect.Y1, a.rect.X1, h - a.rect.Y0},
		"Border":  Array{0, 0, 0},
	}
	if a.dest != nil {
		d["Dest"] = a.dest.array()
	} else {
		d["A"] = Dict{"S": Name("URI"), "URI": String(a.uri)}
	}
	return d
}

// Link makes the rectangle a link to a URI.
func (c *Canvas) Link(x, y, w, h float64, uri string) {
	c.annots = append(c.annots, annot{rect: Rect{x, y, x + w, y + h}, uri: uri, page: c})
}

// LinkTo makes the rectangle a link to a place in the document.
func (c *Canvas) LinkTo(x, y, w, h float64, dest Dest) {
	if dest.Page == nil || dest.Page.w != c.w {
		return
	}
	c.annots = append(c.annots, annot{rect: Rect{x, y, x + w, y + h}, dest: &dest, page: c})
}

// Dest is a place in the document: a page and a distance from its top.
type Dest struct {
	Page *Canvas
	Y    float64
}

func (d Dest) array() Array {
	if d.Page == nil {
		return Array{}
	}
	return Array{d.Page.ref, Name("XYZ"), nil, d.Page.size.Height - d.Y, nil}
}
