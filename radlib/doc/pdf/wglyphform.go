package pdf

import (
	"bytes"
	"math"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/internal/pdfglyph"
	"git.radon.win/radon/radgo/radlib/font/sfnt"
)

// Glyphs of a font that is not embedded are drawn as their outlines, by
// radui's pdfcanvas through internal/pdfglyph. Each outline is written
// once, as a form XObject, and every use places that form: a page of text
// takes a few bytes a glyph instead of the whole outline again (#301).

func init() { pdfglyph.Draw = drawOutlines }

// glyphKey names an outline: a glyph of a parsed font. A variation
// instance is a *sfnt.Font of its own.
type glyphKey struct {
	sf *sfnt.Font
	id sfnt.GlyphID
}

// glyphForm is an outline written to the file. ref is zero for a glyph
// that draws nothing, such as a space.
type glyphForm struct {
	name Name
	ref  Ref
}

// glyphUnit is the unit of an outline form's coordinates, in ems; bboxPad
// is how far, in those units, its bounding box reaches past the outline,
// so that the box, which clips, leaves antialiased edges alone.
const (
	glyphUnit = 0.001
	bboxPad   = 100
)

// drawOutlines is pdfglyph.Draw.
func drawOutlines(canvas any, sf *sfnt.Font, size float64, glyphs []pdfglyph.Glyph) {
	c, ok := canvas.(*Canvas)
	if !ok || c.done || c.w.closed {
		return
	}
	s := math.Round(size*1e4) / 1e4 // as num writes it
	if !(s > 0 && s <= 1e7) {
		return // nothing to see, or far beyond any page (see num)
	}
	var b strings.Builder
	var x, y float64 // the pen the content stream has moved to
	for _, g := range glyphs {
		f := c.w.glyphForm(sf, g.ID)
		if f.ref.Num == 0 || !(math.Abs(g.X) <= 1e7 && math.Abs(g.Y) <= 1e7) {
			continue // draws nothing, or nowhere (NaN too)
		}
		c.xobjRes[f.name] = f.ref
		if b.Len() == 0 {
			x, y = math.Round(g.X*1e4)/1e4, math.Round(g.Y*1e4)/1e4
			b.WriteString("q " + fnums(s, 0, 0, s, x, y) + " cm\n")
		} else {
			// Move from the pen before, in ems: equal advances make
			// equal operators, which compress well. Measuring from
			// where the stream is, not from the glyph before, keeps
			// rounding from adding up.
			dx, dy := math.Round((g.X-x)/s*1e5)/1e5, math.Round((g.Y-y)/s*1e5)/1e5
			if dx != 0 || dy != 0 {
				b.WriteString("1 0 0 1 " + strconv.FormatFloat(dx, 'f', -1, 64) + " " + strconv.FormatFloat(dy, 'f', -1, 64) + " cm ")
				x += dx * s
				y += dy * s
			}
		}
		b.WriteString(Format(f.name) + " Do\n")
	}
	if b.Len() > 0 {
		b.WriteString("Q")
		c.op(b.String())
	}
}

// glyphForm returns the form XObject of a glyph's outline, writing it on
// first use. It fills with the colour and alpha in force where it is
// drawn.
func (w *Writer) glyphForm(sf *sfnt.Font, id sfnt.GlyphID) glyphForm {
	k := glyphKey{sf, id}
	if f, ok := w.glyphForms[k]; ok {
		return f
	}
	var f glyphForm
	if content, box, ok := outlineContent(sf, id); ok {
		f = glyphForm{name: Name("Gl" + strconv.Itoa(len(w.glyphForms))), ref: w.alloc()}
		w.writeStream(f.ref, Dict{
			"Type":      Name("XObject"),
			"Subtype":   Name("Form"),
			"BBox":      Array{math.Floor(box.X0) - bboxPad, math.Floor(box.Y0) - bboxPad, math.Ceil(box.X1) + bboxPad, math.Ceil(box.Y1) + bboxPad},
			"Matrix":    Array{glyphUnit, 0, 0, glyphUnit, 0, 0},
			"Resources": Dict{},
		}, content, true)
	}
	if w.glyphForms == nil {
		w.glyphForms = map[glyphKey]glyphForm{}
	}
	w.glyphForms[k] = f
	return f
}

// outlineContent returns the content stream filling a glyph's outline, in
// thousandths of an em with y down, and the box of its points, or false
// for a glyph with no outline.
func outlineContent(sf *sfnt.Font, id sfnt.GlyphID) ([]byte, Rect, bool) {
	var o sfnt.Outline
	if sf.LoadGlyph(id, &o) != nil || len(o.Segments) == 0 {
		return nil, Rect{}, false
	}
	k := 1 / glyphUnit / float64(sf.UnitsPerEm())
	box := Rect{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	var b bytes.Buffer
	var cx, cy float64 // the current point
	point := func(x, y float64) {
		box = Rect{min(box.X0, x), min(box.Y0, y), max(box.X1, x), max(box.Y1, y)}
		b.WriteString(num(x))
		b.WriteByte(' ')
		b.WriteString(num(y))
		b.WriteByte(' ')
	}
	at := func(p sfnt.Point) (float64, float64) { return float64(p.X) * k, -float64(p.Y) * k }
	open := false
	for _, s := range o.Segments {
		switch s.Op {
		case sfnt.MoveTo:
			if open {
				b.WriteString("h\n")
			}
			cx, cy = at(s.Args[0])
			point(cx, cy)
			b.WriteString("m\n")
			open = true
		case sfnt.LineTo:
			cx, cy = at(s.Args[0])
			point(cx, cy)
			b.WriteString("l\n")
		case sfnt.QuadTo:
			qx, qy := at(s.Args[0])
			x, y := at(s.Args[1])
			point(cx+2.0/3*(qx-cx), cy+2.0/3*(qy-cy))
			point(x+2.0/3*(qx-x), y+2.0/3*(qy-y))
			point(x, y)
			b.WriteString("c\n")
			cx, cy = x, y
		case sfnt.CubicTo:
			point(at(s.Args[0]))
			point(at(s.Args[1]))
			cx, cy = at(s.Args[2])
			point(cx, cy)
			b.WriteString("c\n")
		}
	}
	if open {
		b.WriteString("h\n")
	}
	b.WriteString("f")
	return b.Bytes(), box, true
}
