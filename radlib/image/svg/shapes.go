package svg

import (
	"math"
	"strings"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/web/css"
	"git.radon.win/radon/radgo/radlib/web/css/cascade"
)

// shapeClip resolves a clip-path that is a basic shape, a box or both, for
// a group whose content is built. ok is false when the value is something
// else.
func (c *conv) shapeClip(vs []css.Value, s *cascade.Style, g *Group, bbox gfx.Rect) (cp *ClipPath, ok bool) {
	box, name := "border-box", ""
	var shape css.Value
	for _, v := range vs {
		switch v.Type {
		case css.Whitespace:
		case css.Ident:
			box = strings.ToLower(v.Value)
		case css.Function:
			shape, name = v, strings.ToLower(v.Value)
		default:
			return nil, false
		}
	}
	switch box {
	case "fill-box", "content-box", "padding-box", "stroke-box", "border-box", "margin-box", "view-box":
	default:
		return nil, false
	}
	// A rule may give the same long shape to every element.
	n := len(shape.Children) / repeatValues
	for _, a := range shape.Children {
		n += len(a.Value) / repeatBytes
	}
	if !c.spendN(n) {
		return nil, true
	}
	r := c.boxFor(box, bbox, func() gfx.Rect { return c.groupStrokeBounds(g) })
	b := basicShape{c, s, r}
	rule := gfx.NonZero
	var p *gfx.Path
	switch name {
	case "":
		p = gfx.NewPath().Rect(r)
	case "circle", "ellipse":
		p = b.round(shape.Children, name == "circle")
	case "inset", "rect", "xywh":
		p = b.rect(shape.Children, name)
	case "polygon":
		p, rule = b.polygon(shape.Children)
	case "path":
		var data string
		rule, data = pathFunction(shape)
		p, _ = ParsePathData(data)
		if p != nil {
			p = p.Transform(gfx.Translate(r.X, r.Y))
		}
	default:
		return nil, false
	}
	root := &Group{Transform: gfx.Identity, Opacity: 1}
	if p != nil && !p.Empty() {
		root.Children = []Node{&Path{Data: p, Fill: &Fill{Paint: Color{gfx.RGB(0, 0, 0)}, Opacity: 1, Rule: rule}}}
	}
	return &ClipPath{Transform: gfx.Identity, Root: root}, true
}

// A basicShape resolves the arguments of a CSS basic shape against a box.
type basicShape struct {
	c   *conv
	s   *cascade.Style
	box gfx.Rect
}

// splitAt returns the parts before and after a keyword.
func splitAt(vs []css.Value, keyword string) (before, after []css.Value, found bool) {
	for i, v := range vs {
		if v.Type == css.Ident && strings.EqualFold(v.Value, keyword) {
			return vs[:i], vs[i+1:], true
		}
	}
	return vs, nil, false
}

// length resolves a length, 0 when it is invalid.
func (b basicShape) length(v css.Value, full float64) float64 {
	f, _ := b.c.lengthIn(v, b.s, full)
	return f
}

// round is circle() or ellipse().
func (b basicShape) round(vs []css.Value, circle bool) *gfx.Path {
	size, pos, _ := splitAt(words(vs), "at")
	at := b.position(pos)
	// The distances to the sides.
	l, r := math.Abs(at.X-b.box.X), math.Abs(b.box.X+b.box.W-at.X)
	t, u := math.Abs(at.Y-b.box.Y), math.Abs(b.box.Y+b.box.H-at.Y)
	radius := func(i int, near, far, full float64) float64 {
		if i >= len(size) {
			return near
		}
		if v := size[i]; v.Type != css.Ident {
			return math.Max(0, b.length(v, full))
		} else if strings.EqualFold(v.Value, "farthest-side") {
			return far
		}
		return near
	}
	if circle {
		if len(size) == 1 && size[0].Type == css.Ident {
			switch strings.ToLower(size[0].Value) {
			case "closest-corner":
				d := math.Hypot(math.Min(l, r), math.Min(t, u))
				return ellipsePath(at.X, at.Y, d, d)
			case "farthest-corner":
				d := math.Hypot(math.Max(l, r), math.Max(t, u))
				return ellipsePath(at.X, at.Y, d, d)
			}
		}
		d := radius(0, min(l, r, t, u), max(l, r, t, u), math.Sqrt((b.box.W*b.box.W+b.box.H*b.box.H)/2))
		return ellipsePath(at.X, at.Y, d, d)
	}
	rx := radius(0, math.Min(l, r), math.Max(l, r), b.box.W)
	ry := radius(1, math.Min(t, u), math.Max(t, u), b.box.H)
	if len(size) == 1 && size[0].Type == css.Ident && strings.HasSuffix(strings.ToLower(size[0].Value), "-corner") {
		// The ellipse through the corner, with the proportions of the one
		// that touches the sides: that one's times the root of 2.
		if strings.EqualFold(size[0].Value, "farthest-corner") {
			rx, ry = math.Max(l, r), math.Max(t, u)
		}
		rx, ry = rx*math.Sqrt2, ry*math.Sqrt2
	}
	return ellipsePath(at.X, at.Y, rx, ry)
}

// position resolves a <position>, the center when there is none.
func (b basicShape) position(vs []css.Value) gfx.Point {
	at := gfx.Point{X: b.box.X + b.box.W/2, Y: b.box.Y + b.box.H/2}
	keyword := func(v css.Value) string {
		if v.Type == css.Ident {
			return strings.ToLower(v.Value)
		}
		return ""
	}
	if len(vs) == 4 {
		// A side and the distance from it, twice.
		for i := 0; i < 4; i += 2 {
			switch keyword(vs[i]) {
			case "left":
				at.X = b.box.X + b.length(vs[i+1], b.box.W)
			case "right":
				at.X = b.box.X + b.box.W - b.length(vs[i+1], b.box.W)
			case "top":
				at.Y = b.box.Y + b.length(vs[i+1], b.box.H)
			case "bottom":
				at.Y = b.box.Y + b.box.H - b.length(vs[i+1], b.box.H)
			}
		}
		return at
	}
	for i, v := range vs {
		switch keyword(v) {
		case "left":
			at.X = b.box.X
		case "right":
			at.X = b.box.X + b.box.W
		case "top":
			at.Y = b.box.Y
		case "bottom":
			at.Y = b.box.Y + b.box.H
		case "":
			if i == 0 {
				at.X = b.box.X + b.length(v, b.box.W)
			} else {
				at.Y = b.box.Y + b.length(v, b.box.H)
			}
		}
	}
	return at
}

// polygon is polygon().
func (b basicShape) polygon(vs []css.Value) (*gfx.Path, gfx.FillRule) {
	rule := gfx.NonZero
	p := gfx.NewPath()
	n := 0
	for _, part := range css.SplitCommas(vs) {
		w := words(part)
		if len(w) > 0 && w[0].Type == css.Ident {
			if strings.EqualFold(w[0].Value, "evenodd") {
				rule = gfx.EvenOdd
			}
			continue // the rule, and rounded corners, which no browser has
		}
		if len(w) != 2 {
			continue
		}
		x, y := b.box.X+b.length(w[0], b.box.W), b.box.Y+b.length(w[1], b.box.H)
		if n == 0 {
			p.MoveTo(x, y)
		} else {
			p.LineTo(x, y)
		}
		n++
	}
	if n == 0 {
		return nil, rule
	}
	return p.Close(), rule
}

// rect is inset(), rect() or xywh().
func (b basicShape) rect(vs []css.Value, name string) *gfx.Path {
	size, corners, _ := splitAt(words(vs), "round")
	if len(size) == 0 {
		return nil
	}
	x0, y0, x1, y1 := b.box.X, b.box.Y, b.box.X+b.box.W, b.box.Y+b.box.H
	switch name {
	case "inset":
		four := fourSides(size)
		y0 += b.length(four[0], b.box.H)
		x1 -= b.length(four[1], b.box.W)
		y1 -= b.length(four[2], b.box.H)
		x0 += b.length(four[3], b.box.W)
	case "rect":
		if len(size) != 4 {
			return nil
		}
		edge := func(v css.Value, full, auto float64) float64 {
			if v.Type == css.Ident {
				return auto
			}
			return b.length(v, full)
		}
		top, right := edge(size[0], b.box.H, 0), edge(size[1], b.box.W, b.box.W)
		bottom, left := edge(size[2], b.box.H, b.box.H), edge(size[3], b.box.W, 0)
		x0, y0, x1, y1 = b.box.X+left, b.box.Y+top, b.box.X+math.Max(left, right), b.box.Y+math.Max(top, bottom)
	case "xywh":
		if len(size) != 4 {
			return nil
		}
		x0 += b.length(size[0], b.box.W)
		y0 += b.length(size[1], b.box.H)
		x1 = x0 + b.length(size[2], b.box.W)
		y1 = y0 + b.length(size[3], b.box.H)
	}
	w, h := x1-x0, y1-y0
	if w <= 0 || h <= 0 {
		return nil
	}
	// The corners from the top left one on, like border-radius.
	var rx, ry [4]float64
	if len(corners) > 0 {
		across, down := corners, corners
		for i, v := range corners {
			if v.IsDelim('/') {
				across, down = corners[:i], corners[i+1:]
				break
			}
		}
		if len(across) == 0 || len(down) == 0 {
			return nil
		}
		a, d := fourSides(across), fourSides(down)
		for i := range rx {
			rx[i] = math.Max(0, b.length(a[i], b.box.W))
			ry[i] = math.Max(0, b.length(d[i], b.box.H))
		}
	}
	// Radii too big for a side make all of them smaller.
	k := 1.0
	for _, f := range [...][2]float64{{w, rx[0] + rx[1]}, {w, rx[2] + rx[3]}, {h, ry[0] + ry[3]}, {h, ry[1] + ry[2]}} {
		if f[1] > f[0] {
			k = math.Min(k, f[0]/f[1])
		}
	}
	for i := range rx {
		if rx[i], ry[i] = rx[i]*k, ry[i]*k; rx[i] == 0 || ry[i] == 0 {
			rx[i], ry[i] = 0, 0
		}
	}
	const q = 1 - 0.5522847498307936
	p := gfx.NewPath().MoveTo(x0+rx[0], y0).LineTo(x1-rx[1], y0)
	if rx[1] > 0 {
		p.CubicTo(x1-q*rx[1], y0, x1, y0+q*ry[1], x1, y0+ry[1])
	}
	p.LineTo(x1, y1-ry[2])
	if rx[2] > 0 {
		p.CubicTo(x1, y1-q*ry[2], x1-q*rx[2], y1, x1-rx[2], y1)
	}
	p.LineTo(x0+rx[3], y1)
	if rx[3] > 0 {
		p.CubicTo(x0+q*rx[3], y1, x0, y1-q*ry[3], x0, y1-ry[3])
	}
	p.LineTo(x0, y0+ry[0])
	if rx[0] > 0 {
		p.CubicTo(x0, y0+q*ry[0], x0+q*rx[0], y0, x0+rx[0], y0)
	}
	return p.Close()
}

// fourSides repeats one to four values for the four sides or corners, as
// margin and border-radius do.
func fourSides(vs []css.Value) [4]css.Value {
	switch len(vs) {
	case 1:
		return [4]css.Value{vs[0], vs[0], vs[0], vs[0]}
	case 2:
		return [4]css.Value{vs[0], vs[1], vs[0], vs[1]}
	case 3:
		return [4]css.Value{vs[0], vs[1], vs[2], vs[1]}
	}
	return [4]css.Value(vs[:4])
}
