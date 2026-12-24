package sfnt

import (
	"encoding/binary"
	"fmt"
	"math"
	"slices"
)

// maxSubsetGlyf bounds the outlines SubsetInstance writes: a small hostile
// font can use one large glyph many times.
const maxSubsetGlyf = 1 << 27

// SubsetInstance is SubsetRenumbered for the instance f of a variable font
// (see Instance): the result is a static TrueType font whose glyph i draws
// order[i] as f does, with f's advance. Composite glyphs are written as
// plain outlines, so no glyphs are appended, and the hinting programs are
// left out. A glyph that cannot be read draws nothing. The result has no
// name table (San Francisco's has 50 kB), and OS/2 and hhea stay the
// default instance's.
//
// It returns an error wrapping ErrUnsupported for a font without TrueType
// outlines. It returns one wrapping ErrMalformed, as SubsetRenumbered
// does, when order is empty, has more than 65,535 glyphs or names a
// glyph the font does not have (that error also wraps ErrNoGlyph), when
// the head or hhea table is missing or short, and when the outlines would
// take more than 128 MiB.
//
// Experimental: new in 0.5.
func (f *Font) SubsetInstance(order []GlyphID) ([]byte, error) {
	if f.glyf == nil {
		return nil, fmt.Errorf("%w: an instance without TrueType outlines", ErrUnsupported)
	}
	for _, g := range order {
		if int(g) >= f.numGlyphs {
			return nil, glyphRangeError(g)
		}
	}
	if len(order) == 0 || len(order) > 0xFFFF {
		return nil, fmt.Errorf("%w: %d glyphs", ErrMalformed, len(order))
	}
	be := binary.BigEndian
	tables := map[string][]byte{}
	for _, name := range []string{"head", "hhea", "OS/2"} {
		if t := f.tables[tag(name)]; t != nil {
			tables[name] = slices.Clone([]byte(t))
		}
	}
	if len(tables["head"]) < 54 || len(tables["hhea"]) < 36 {
		return nil, fmt.Errorf("%w: head or hhea table", ErrMalformed)
	}
	if p := f.post; len(p) >= 32 {
		np := slices.Clone([]byte(p[:32]))
		be.PutUint32(np, 0x00030000) // no glyph names
		tables["post"] = np
	}

	var glyf, loca, hmtx []byte
	var o Outline
	maxPoints, maxContours := 0, 0
	for _, g := range order {
		if f.LoadGlyph(g, &o) != nil {
			o.Segments = o.Segments[:0]
		}
		loca = be.AppendUint32(loca, uint32(len(glyf)))
		d, points, contours, xMin := encodeGlyph(o.Segments)
		if points > 0xFFFF || contours > 0x7FFF {
			d, points, contours, xMin = nil, 0, 0, 0
		}
		if len(glyf)+len(d) > maxSubsetGlyf {
			return nil, fmt.Errorf("%w: outlines of more than %d bytes", ErrMalformed, maxSubsetGlyf)
		}
		glyf = append(glyf, d...)
		for len(glyf)%4 != 0 {
			glyf = append(glyf, 0)
		}
		maxPoints, maxContours = max(maxPoints, points), max(maxContours, contours)
		hmtx = be.AppendUint16(hmtx, uint16(f.AdvanceWidth(g)))
		hmtx = be.AppendUint16(hmtx, uint16(xMin))
	}
	loca = be.AppendUint32(loca, uint32(len(glyf)))
	if len(glyf) == 0 {
		glyf = make([]byte, 4) // some readers refuse an empty table
	}
	tables["glyf"], tables["loca"], tables["hmtx"] = glyf, loca, hmtx
	be.PutUint16(tables["head"][50:], 1) // long loca
	be.PutUint16(tables["hhea"][34:], uint16(len(order)))
	maxp := make([]byte, 32)
	be.PutUint32(maxp, 0x00010000)
	be.PutUint16(maxp[4:], uint16(len(order)))
	be.PutUint16(maxp[6:], uint16(maxPoints))
	be.PutUint16(maxp[8:], uint16(maxContours))
	be.PutUint16(maxp[14:], 1) // maxZones: no twilight zone
	tables["maxp"] = maxp
	return assemble(tables, false), nil
}

// glyphRangeError is SubsetInstance's error for a glyph the font does
// not have. It reads as SubsetRenumbered's and also matches ErrNoGlyph,
// which SubsetInstance returned alone in 0.5.0.
type glyphRangeError GlyphID

func (g glyphRangeError) Error() string {
	return fmt.Sprintf("%v: glyph %d out of range", ErrMalformed, GlyphID(g))
}

func (g glyphRangeError) Unwrap() []error { return []error{ErrMalformed, ErrNoGlyph} }

// encodeGlyph writes the outline segs, of lines and quadratic curves, as a
// simple glyph of the glyf table, and returns it with its numbers of
// points and contours and its smallest x. An outline of nothing is no
// data.
func encodeGlyph(segs []Segment) (d []byte, points, contours int, xMin int16) {
	type point struct {
		x, y int16
		on   bool
	}
	at := func(p Point, on bool) point {
		r := func(v float32) int16 {
			return int16(math.Round(max(-32768, min(32767, float64(v)))))
		}
		return point{r(p.X), r(p.Y), on}
	}
	var pts []point
	var ends []int
	start := 0
	end := func() {
		// The outline ends where it began; glyf closes contours itself.
		if n := len(pts); n > start+1 && pts[n-1] == pts[start] {
			pts = pts[:n-1]
		}
		if len(pts) > start {
			ends = append(ends, len(pts)-1)
		}
		start = len(pts)
	}
	for _, s := range segs {
		switch s.Op {
		case MoveTo:
			end()
			pts = append(pts, at(s.Args[0], true))
		case LineTo:
			pts = append(pts, at(s.Args[0], true))
		case QuadTo:
			pts = append(pts, at(s.Args[0], false), at(s.Args[1], true))
		}
	}
	end()
	if len(pts) == 0 {
		return nil, 0, 0, 0
	}
	box := [4]int16{pts[0].x, pts[0].y, pts[0].x, pts[0].y}
	for _, p := range pts {
		box = [4]int16{min(box[0], p.x), min(box[1], p.y), max(box[2], p.x), max(box[3], p.y)}
	}
	be := binary.BigEndian
	d = be.AppendUint16(d, uint16(len(ends)))
	for _, v := range box {
		d = be.AppendUint16(d, uint16(v))
	}
	for _, e := range ends {
		d = be.AppendUint16(d, uint16(e))
	}
	d = be.AppendUint16(d, 0) // no instructions
	var flags, xs, ys []byte
	delta := func(v int, short, same byte, out []byte) (byte, []byte) {
		v = max(-32768, min(32767, v)) // more only between ends of a huge glyph
		switch {
		case v == 0:
			return same, out
		case v > 0 && v < 256:
			return short | same, append(out, byte(v))
		case v < 0 && v > -256:
			return short, append(out, byte(-v))
		}
		return 0, be.AppendUint16(out, uint16(int16(v)))
	}
	prev := point{}
	for i, p := range pts {
		var fx, fy, on byte
		fx, xs = delta(int(p.x)-int(prev.x), 0x02, 0x10, xs)
		fy, ys = delta(int(p.y)-int(prev.y), 0x04, 0x20, ys)
		if p.on {
			on = 0x01
		}
		if i == 0 {
			on |= 0x40 // contours may overlap, as those of variable fonts do
		}
		flags = append(flags, on|fx|fy)
		prev = p
	}
	// A flag that comes again is written once with a count.
	for i := 0; i < len(flags); {
		n := 1
		for i+n < len(flags) && flags[i+n] == flags[i] && n < 256 {
			n++
		}
		if n > 2 {
			d = append(d, flags[i]|0x08, byte(n-1))
		} else {
			d = append(d, flags[i:i+n]...)
		}
		i += n
	}
	d = append(append(d, xs...), ys...)
	return d, len(pts), len(ends), box[0]
}
