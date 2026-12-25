package render

import (
	"bufio"
	"context"
	"errors"
	"io"
	"math"
	"strconv"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// svgDetail is how much finer than a unit of the SVG its drawing is, as it
// can be enlarged.
const svgDetail = 8

// WriteSVG writes d to w as an SVG 1.1 document. Its size in inches is the
// size of the picture divided by Options.DPI, and its unit is a canvas unit.
// As it can be enlarged, it has finer dashes and smaller text than an [Image]
// of the size, which shows them as lines and bars. Text is written as shapes, so it looks the same without the font, but can't
// be searched. The errors are those of [Draw], and those of w. With
// ErrTooLarge the SVG is complete, but holds only what was drawn.
func WriteSVG(ctx context.Context, w io.Writer, d *drawing.Drawing, opt *Options) error {
	o, err := options(d, opt)
	if err != nil {
		return err
	}
	v, pg, err := plan(ctx, d, &o)
	if err != nil {
		return err
	}
	s := &svgWriter{out: w}
	s.w = bufio.NewWriter(s)
	s.str(`<svg xmlns="http://www.w3.org/2000/svg" width="`)
	s.num(v.Width / o.DPI)
	s.str(`in" height="`)
	s.num(v.Height / o.DPI)
	s.str(`in" viewBox="0 0`)
	s.nums(v.Width, v.Height)
	s.str("\">\n")
	cut := draw(ctx, s, d, &o, v, pg, svgDetail)
	if cut != nil && !errors.Is(cut, ErrTooLarge) {
		return cut
	}
	s.str("</svg>\n")
	if err := s.w.Flush(); err != nil { // has any error of before
		return err
	}
	return cut
}

// svgWriter is a target that writes SVG elements.
type svgWriter struct {
	out   io.Writer
	err   error         // of out
	w     *bufio.Writer // to the svgWriter itself, which passes it on
	buf   []byte
	clips int // nested svg elements that are open
}

func (s *svgWriter) Write(b []byte) (int, error) {
	n, err := s.out.Write(b)
	if err != nil {
		s.err = err
	}
	return n, err
}

func (s *svgWriter) str(t string) { s.w.WriteString(t) }

// num writes a number, to a thousandth.
func (s *svgWriter) num(v float64) {
	v = math.Round(v*1000) / 1000
	if v == 0 {
		v = 0 // not -0
	}
	s.buf = strconv.AppendFloat(s.buf[:0], v, 'f', -1, 64)
	s.w.Write(s.buf)
}

// nums writes numbers with a space before each.
func (s *svgWriter) nums(vs ...float64) {
	for _, v := range vs {
		s.w.WriteByte(' ')
		s.num(v)
	}
}

func (s *svgWriter) attr(name string, v float64) {
	s.str(" " + name + `="`)
	s.num(v)
	s.str(`"`)
}

func (s *svgWriter) paint(name string, p gfx.Paint) {
	c, _ := p.(gfx.Color)
	s.str(" " + name + `="` + c.WithAlpha(255).String() + `"`)
	if c.A != 255 {
		s.attr(name+"-opacity", float64(c.A)/255)
	}
}

func (s *svgWriter) Save() {}

func (s *svgWriter) Restore() {
	for ; s.clips > 0; s.clips-- {
		s.str("</svg>\n")
	}
}

// ClipRect clips by a nested svg element, which, unlike a clipPath, needs no
// name that could be taken where the SVG is put into a page.
func (s *svgWriter) ClipRect(r gfx.Rect) {
	s.clips++
	s.str("<svg")
	s.attr("x", r.X)
	s.attr("y", r.Y)
	s.attr("width", r.W)
	s.attr("height", r.H)
	s.str(` viewBox="`)
	s.num(r.X)
	s.nums(r.Y, r.W, r.H)
	s.str("\">\n")
}

func (s *svgWriter) FillRect(r gfx.Rect, p gfx.Paint) {
	s.str("<rect")
	s.attr("x", r.X)
	s.attr("y", r.Y)
	s.attr("width", r.W)
	s.attr("height", r.H)
	s.paint("fill", p)
	s.str("/>\n")
}

func (s *svgWriter) path(p *gfx.Path) {
	s.str(`<path d="`)
	p.Walk(func(op gfx.PathOp, pts []gfx.Point) {
		s.w.WriteByte("MLQCZ"[op])
		for i, q := range pts {
			if i > 0 {
				s.w.WriteByte(' ')
			}
			s.num(q.X)
			s.nums(q.Y)
		}
	})
	s.str(`"`)
}

func (s *svgWriter) Fill(p *gfx.Path, paint gfx.Paint) {
	s.path(p)
	s.paint("fill", paint)
	if p.Rule == gfx.EvenOdd {
		s.str(` fill-rule="evenodd"`)
	}
	s.str("/>\n")
}

func (s *svgWriter) Stroke(p *gfx.Path, st gfx.StrokeStyle, paint gfx.Paint) {
	s.path(p)
	s.str(` fill="none"`)
	s.paint("stroke", paint)
	s.attr("stroke-width", st.Width)
	if st.Cap == gfx.RoundCap {
		s.str(` stroke-linecap="round" stroke-linejoin="round"`)
	} else {
		s.str(` stroke-miterlimit="10"`)
	}
	s.str("/>\n")
}
