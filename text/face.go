package text

import (
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radlib-go/font/sfnt"
	"git.radon.win/radon/radlib-go/unicode/bidi"
	"git.radon.win/radon/radlib-go/unicode/segment"
)

// Face is a list of fonts at one size: the first font is the primary one,
// and characters it lacks are taken from the others in order. Sizes and
// every measurement derived from a face are in logical pixels (the units
// drawing code uses before the window's HiDPI scale is applied).
type Face struct {
	Fonts []*Font
	Size  float64 // em size in logical pixels
}

// NewFace returns a face of the given em size using fonts in fallback
// order.
func NewFace(size float64, fonts ...*Font) *Face {
	return &Face{Fonts: fonts, Size: size}
}

// Metrics are vertical font metrics in logical pixels. Ascent and Descent
// are both positive distances from the baseline.
type Metrics struct {
	Ascent, Descent, LineGap float64
	CapHeight, XHeight       float64 // 0 when the font does not say
}

// LineHeight is the baseline-to-baseline distance.
func (m Metrics) LineHeight() float64 { return m.Ascent + m.Descent + m.LineGap }

// Metrics returns the primary font's metrics at the face's size.
func (f *Face) Metrics() Metrics {
	if len(f.Fonts) == 0 {
		return Metrics{}
	}
	return f.fontMetrics(f.Fonts[0])
}

func (f *Face) fontMetrics(fo *Font) Metrics {
	m := fo.metrics
	k := f.Size / fo.upem
	return Metrics{
		Ascent:    float64(m.Ascent) * k,
		Descent:   -float64(m.Descent) * k,
		LineGap:   float64(m.LineGap) * k,
		CapHeight: float64(m.CapHeight) * k,
		XHeight:   float64(m.XHeight) * k,
	}
}

// Glyph is one positioned glyph of shaped text.
type Glyph struct {
	Font    *Font
	ID      sfnt.GlyphID
	X, Y    float64 // pen position relative to the start of the run, y down
	Advance float64
	Cluster int // byte offset in the source string of the character it shows
	r       rune
}

// Run is a shaped stretch of text in one direction. Glyphs are in visual
// (left to right) order.
type Run struct {
	Glyphs     []Glyph
	Size       float64 // em size the glyphs were shaped at
	X          float64 // offset of the run from the start of its line
	Advance    float64
	Start, End int // byte range in the source string
	RTL        bool
}

// Advance returns the width of s shaped left to right on one line.
func (f *Face) Advance(s string) float64 {
	return f.Shape(s, false).Advance
}

// Shape converts s to positioned glyphs: characters are mapped through
// each font's cmap, with fallback per grapheme cluster, and pairs from the
// same font are kerned. When rtl is set the glyphs come out in visual
// order for right-to-left display, with mirrored brackets. Shape does no
// bidi reordering itself; Layout does that.
func (f *Face) Shape(s string, rtl bool) Run {
	return f.shape(s, 0, len(s), rtl, nil)
}

// shape shapes s[start:end], appending glyphs to buf.
func (f *Face) shape(s string, start, end int, rtl bool, buf []Glyph) Run {
	if cap(buf) < end-start {
		buf = make([]Glyph, 0, end-start) // at most one glyph per byte
	}
	run := Run{Start: start, End: end, RTL: rtl, Size: f.Size, Glyphs: buf[:0]}
	if len(f.Fonts) == 0 {
		return run
	}
	// Collect glyphs in logical order, one grapheme cluster at a time,
	// then reverse clusters for right-to-left runs.
	type cluster struct{ first, n int }
	var clusters []cluster
	seg := s[start:end]
	off := start
	for g := range segment.Graphemes(seg) {
		fo := f.pick(g)
		c := cluster{first: len(run.Glyphs)}
		for i, r := range g {
			if rtl {
				if m, ok := bidi.Mirror(r); ok && fo.Has(m) {
					r = m
				}
			}
			id := fo.glyph(r)
			if id == 0 && ignorable(r) {
				continue // ZWJ, variation selectors and the like
			}
			if id == 0 && (r == '\t' || r == '\n' || r == '\r' || r == 0x2028 || r == 0x2029 || r == 0x85) {
				r = ' ' // line ends are hidden by Layout
				id = fo.glyph(r)
			}
			run.Glyphs = append(run.Glyphs, Glyph{
				Font: fo, ID: id, Advance: fo.advance(r, id) * f.Size / fo.upem, Cluster: off + i, r: r,
			})
		}
		c.n = len(run.Glyphs) - c.first
		clusters = append(clusters, c)
		off += len(g)
	}
	if rtl {
		vis := make([]Glyph, 0, len(run.Glyphs))
		for i := len(clusters) - 1; i >= 0; i-- {
			c := clusters[i]
			vis = append(vis, run.Glyphs[c.first:c.first+c.n]...)
		}
		copy(run.Glyphs, vis)
	}
	// Kern and position in visual order.
	x := 0.0
	for i := range run.Glyphs {
		g := &run.Glyphs[i]
		if i > 0 {
			p := &run.Glyphs[i-1]
			if p.Font == g.Font {
				if k := g.Font.kern(p.r, g.r, p.ID, g.ID); k != 0 {
					kk := float64(k) * f.Size / g.Font.upem
					p.Advance += kk
					x += kk
				}
			}
		}
		g.X = x
		x += g.Advance
	}
	run.Advance = x
	return run
}

// pick returns the first font that has every visible character of the
// grapheme cluster g, or failing that the first that has its base
// character, or the primary font.
func (f *Face) pick(g string) *Font {
	if len(g) == 1 && g[0] < 128 {
		b := g[0]
		if b > ' ' && b != 0x7f {
			for _, fo := range f.Fonts {
				if fo.ascii[b] != 0 {
					return fo
				}
			}
		}
		return f.Fonts[0]
	}
	base, _ := utf8.DecodeRuneInString(g)
	var baseFont *Font
	for _, fo := range f.Fonts {
		all := true
		for i, r := range g {
			if fo.Has(r) {
				continue
			}
			if i == 0 {
				if unicode.IsSpace(r) || unicode.IsControl(r) {
					continue
				}
				all = false
				break
			}
			if !ignorable(r) {
				all = false
				break
			}
		}
		if all {
			return fo
		}
		if baseFont == nil && fo.Has(base) {
			baseFont = fo
		}
	}
	if baseFont != nil {
		return baseFont
	}
	return f.Fonts[0]
}

// ignorable reports default-ignorable code points that may be dropped when
// a font has no glyph for them.
func ignorable(r rune) bool {
	switch {
	case r == 0x200C || r == 0x200D || r == 0x2060 || r == 0xFEFF || r == 0x00AD:
		return true
	case r >= 0xFE00 && r <= 0xFE0F, r >= 0xE0100 && r <= 0xE01EF:
		return true // variation selectors
	case r >= 0x200E && r <= 0x200F, r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069:
		return true // bidi controls
	case r >= 0xE0000 && r <= 0xE007F:
		return true // tags
	}
	return false
}
