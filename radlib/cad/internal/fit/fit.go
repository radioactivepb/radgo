// Package fit holds what cad/dxf and cad/dwg do with entities, names and
// strings that a file cannot hold as they are: which entities have no valid
// form and are left out, and how the rest is mended.
package fit

import (
	"math"
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/cad/internal/arcsweep"
	isheet "git.radon.win/radon/radgo/radlib/cad/internal/sheet"
)

const (
	// MaxText is the most characters of a TEXT value, a description or a font
	// file name.
	MaxText = 255
	// MaxName is the most bytes of a table name, as it is stored.
	MaxName = 255
	// MaxPattern is the most elements of a linetype's pattern.
	MaxPattern = 12
)

// Writable reports whether e makes a valid entity. These do not: polylines
// with fewer than two vertices, hatches with no usable loop, circles and arcs
// with no positive radius, arcs that sweep nothing, ellipses and splines that
// are not well formed, and text with no characters or a negative height. The
// numbers of e are finite.
func Writable(e drawing.Entity) bool {
	switch v := e.(type) {
	case *drawing.Line:
		return true
	case *drawing.Circle:
		return v.Radius > 0
	case *drawing.Arc:
		kind, _, _ := ArcAngles(v)
		return v.Radius > 0 && kind != arcsweep.Empty
	case *drawing.Polyline:
		return len(v.Vertices) >= 2
	case *drawing.Ellipse:
		_, ratio, p0, p1 := Ellipse(v)
		return ratio > 0 && p0 != p1
	case *drawing.Spline:
		n := len(v.ControlPoints)
		if v.Degree < 1 || v.Degree > 25 || n < v.Degree+1 || len(v.Knots) != n+v.Degree+1 {
			return false
		}
		return slices.IsSorted(v.Knots) && v.Knots[len(v.Knots)-1] > v.Knots[0]
	case *drawing.Text:
		return v.Height >= 0 && !math.IsInf(v.Height, 0) && strings.TrimSpace(v.Value) != ""
	case *drawing.Hatch:
		return slices.ContainsFunc(v.Loops, usable)
	}
	return false
}

// usable reports whether a loop of a hatch can bound an area: three or more
// vertices, or two with a bulge (a circle).
func usable(l []drawing.Vertex) bool {
	return len(l) >= 3 || len(l) == 2 && (l[0].Bulge != 0 || l[1].Bulge != 0)
}

// HatchLoops returns the loops of a hatch that can bound an area.
func HatchLoops(loops [][]drawing.Vertex) [][]drawing.Vertex {
	var out [][]drawing.Vertex
	for _, l := range loops {
		if usable(l) {
			out = append(out, l)
		}
	}
	return out
}

// Ellipse returns the major axis, ratio and start and end parameters of e as
// a file needs them: ratio at most 1 (a larger one swaps the axes),
// parameters in [0, 2π), and a full turn as 0 to 2π. A ratio of 0 means the
// ellipse is not valid.
func Ellipse(e *drawing.Ellipse) (major drawing.Point, ratio, p0, p1 float64) {
	major, ratio, p0, p1 = e.MajorAxis, e.Ratio, e.StartParam, e.EndParam
	if !(ratio >= 1e-10) || (major.X == 0 && major.Y == 0) {
		return major, 0, 0, 0
	}
	if ratio > 1 {
		// The minor axis is the longer one: make it the major axis, which
		// moves the parameter by a quarter turn.
		major = drawing.Point{X: -major.Y * ratio, Y: major.X * ratio}
		if math.IsInf(major.X, 0) || math.IsInf(major.Y, 0) {
			return major, 0, 0, 0
		}
		ratio = 1 / ratio
		p0 -= math.Pi / 2
		p1 -= math.Pi / 2
	}
	const turn = 2 * math.Pi
	if span := p1 - p0; span >= turn || span <= -turn {
		return major, ratio, 0, turn
	}
	p0, p1 = math.Mod(p0, turn), math.Mod(p1, turn)
	if p0 < 0 {
		p0 += turn
	}
	if p1 < 0 {
		p1 += turn
	}
	return major, ratio, p0, p1
}

// ArcAngles returns how v is written and its angles in degrees, in [0, 360).
// The sweep comes from the angle difference before either angle is reduced
// (see cad/internal/arcsweep), so a near-full turn is not collapsed to
// nothing, nor a sliver turned into a full turn.
func ArcAngles(v *drawing.Arc) (arcsweep.Kind, float64, float64) {
	a, b := arcsweep.Reduce(v.StartAngle, 360), arcsweep.Reduce(v.EndAngle, 360)
	return arcsweep.Classify(arcsweep.Sweep(v.StartAngle, v.EndAngle), a, b, 360), a, b
}

// TextHeight returns the height of a TEXT of height 0 (the text style's
// height, which [drawing.TextStyle] does not record): opt, or if that is 0
// AutoCAD's default $TEXTSIZE in the units u.
func TextHeight(u drawing.Units, opt float64) float64 {
	if opt > 0 {
		return opt
	}
	switch u {
	case drawing.Inches:
		return 0.2
	case drawing.Points:
		return 2.5 * 72 / 25.4
	}
	return 2.5
}

// Kind is the name of e's type in DXF.
func Kind(e drawing.Entity) string {
	switch e.(type) {
	case *drawing.Line:
		return "LINE"
	case *drawing.Circle:
		return "CIRCLE"
	case *drawing.Arc:
		return "ARC"
	case *drawing.Polyline:
		return "LWPOLYLINE"
	case *drawing.Ellipse:
		return "ELLIPSE"
	case *drawing.Spline:
		return "SPLINE"
	case *drawing.Text:
		return "TEXT"
	case *drawing.Hatch:
		return "HATCH"
	}
	return "other"
}

// Count adds e to the entities that were left out, by type.
func Count(skipped *map[string]int, e drawing.Entity) {
	if *skipped == nil {
		*skipped = map[string]int{}
	}
	(*skipped)[Kind(e)]++
}

// Pattern returns the pattern of a linetype as a file can have it: no more
// than MaxPattern elements, and none if they have no length.
func Pattern(p []float64) []float64 {
	p = p[:min(len(p), MaxPattern)]
	total := 0.0
	for _, v := range p {
		total += math.Abs(v)
	}
	if total == 0 || math.IsInf(total, 0) {
		return nil // a solid line
	}
	return p
}

// Text cuts s to MaxText characters.
func Text(s string) string {
	n := 0
	for i := range s {
		if n == MaxText {
			return s[:i]
		}
		n++
	}
	return s
}

// Name returns the name of a layer, linetype or text style without what
// AutoCAD does not allow in it, cut where a DXF file would cut it: at MaxName
// bytes, in which unicode says whether other characters than ASCII are UTF-8
// or \U+XXXX escapes.
func Name(s string, unicode bool) string {
	s = isheet.CleanName(s)
	n := 0
	for i, r := range s {
		switch {
		case r == '^':
			n += len("^ ")
		case r < 0x80:
			n++
		case unicode:
			n += len(string(r))
		case r < 0x10000:
			n += len(`\U+0000`)
		default:
			n += 2 * len(`\U+0000`)
		}
		if n > MaxName {
			return strings.TrimSpace(s[:i])
		}
	}
	return s
}

// Drawing returns d with everything mended that a file cannot hold and
// without the entities that are not [Writable], which it counts in skipped.
// It does not change d: what is mended is a copy, and the rest is shared.
// textHeight is for TEXT of height 0, and unicode as in [Name].
func Drawing(d *drawing.Drawing, textHeight float64, unicode bool) (out *drawing.Drawing, skipped map[string]int) {
	c := *d
	long := map[string]string{} // many entities can share a long name
	name := func(s string) string {
		if len(s) <= 20 && !strings.ContainsFunc(s, func(r rune) bool { return r < 32 || r >= 127 }) {
			return isheet.CleanName(s)
		}
		n, ok := long[s]
		if !ok {
			n = Name(s, unicode)
			long[s] = n
		}
		return n
	}

	c.Layers = nil
	for _, l := range d.Layers {
		if l.Name, l.Linetype = name(l.Name), name(l.Linetype); l.Name != "" {
			c.Layers = append(c.Layers, l)
		}
	}
	c.Linetypes = nil
	for _, lt := range d.Linetypes {
		if lt.Name = name(lt.Name); lt.Name != "" {
			lt.Description, lt.Pattern = Text(lt.Description), Pattern(lt.Pattern)
			c.Linetypes = append(c.Linetypes, lt)
		}
	}
	c.TextStyles = nil
	for _, s := range d.TextStyles {
		if s.Name = name(s.Name); s.Name != "" {
			s.FontFile, s.Family = Text(s.FontFile), Text(s.Family)
			c.TextStyles = append(c.TextStyles, s)
		}
	}
	c.Entities = make([]drawing.Entity, 0, len(d.Entities))
	for _, e := range d.Entities {
		if !Writable(e) {
			Count(&skipped, e)
			continue
		}
		c.Entities = append(c.Entities, entity(e, textHeight, name))
	}
	return &c, skipped
}

// styled returns e, or a copy with the style st if that is another.
func styled[T any, P interface {
	*T
	drawing.Entity
}](e P, st drawing.Style) drawing.Entity {
	if *e.EntityStyle() == st {
		return e
	}
	c := *e
	*P(&c).EntityStyle() = st
	return P(&c)
}

// entity returns e, or a mended copy where it needs one.
func entity(e drawing.Entity, textHeight float64, name func(string) string) drawing.Entity {
	st := *e.EntityStyle()
	st.Layer, st.Linetype = name(st.Layer), name(st.Linetype)
	switch v := e.(type) {
	case *drawing.Line:
		return styled(v, st)
	case *drawing.Circle:
		return styled(v, st)
	case *drawing.Arc:
		return styled(v, st)
	case *drawing.Polyline:
		return styled(v, st)
	case *drawing.Spline:
		return styled(v, st)
	case *drawing.Ellipse:
		c := *v
		c.Style = st
		if c.MajorAxis, c.Ratio, c.StartParam, c.EndParam = Ellipse(v); c != *v {
			return &c
		}
	case *drawing.Hatch:
		if loops := HatchLoops(v.Loops); len(loops) < len(v.Loops) {
			return &drawing.Hatch{Style: st, Loops: loops}
		}
		return styled(v, st)
	case *drawing.Text:
		c := *v
		c.Style = st
		if c.Height == 0 {
			c.Height = textHeight
		}
		c.WidthScale = max(c.WidthScale, 0)
		if c.HAlign < 0 || c.HAlign > 5 {
			c.HAlign = drawing.AlignLeft
		}
		if c.VAlign < 0 || c.VAlign > 3 {
			c.VAlign = drawing.VAlignBaseline
		}
		if c.Value, c.TextStyle = Text(c.Value), name(c.TextStyle); c != *v {
			return &c
		}
	}
	return e
}
