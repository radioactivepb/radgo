package svg

import (
	"math"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	fg "git.radon.win/radon/radgo/radlib/image/gfx/filtergraph"
	"git.radon.win/radon/radgo/radlib/web/css"
	"git.radon.win/radon/radgo/radlib/web/css/cascade"
)

// maxFilterPrimitives bounds the primitives read from one <filter>.
const maxFilterPrimitives = fg.DefaultMaxNodes

// filters resolves an element's filter property into g.Filters. It
// reports false when the element must not render: a filter that cannot
// be used (no primitives, an empty or invalid region, objectBoundingBox
// units on content with an empty bounding box), as resvg and Chrome do.
// A malformed property is ignored and the element renders unfiltered.
func (c *conv) filters(e *Element, g *Group, s *cascade.Style, bbox func() (gfx.Rect, bool)) bool {
	if c.noFilter[e] {
		return true
	}
	vs := css.TrimWhitespace(s.Value("filter"))
	if len(vs) == 0 || (len(vs) == 1 && vs[0].Type == css.Ident && strings.EqualFold(vs[0].Value, "none")) {
		return true
	}
	var out []*Filter
	invalid := false
	// box is what the next filter's input stays inside.
	box, drawn := gfx.Rect{}, false
	measured := false
	for _, v := range vs {
		if v.Type == css.Whitespace {
			continue
		}
		var href string
		switch {
		case v.Type == css.URL:
			href = v.Value
		case v.IsFunction("url"):
			args := css.TrimWhitespace(v.Children)
			if len(args) != 1 || args[0].Type != css.String {
				return true
			}
			href = args[0].Value
		case v.Type == css.Function:
			f, ok := c.filterFunction(v, s)
			if !ok {
				return true // a malformed list is ignored
			}
			if !measured {
				box, drawn = c.visualBounds(g)
				measured = true
			}
			if !drawn {
				continue // nothing to filter
			}
			fl := f(box)
			box = fl.Rect
			out = append(out, fl)
			continue
		default:
			return true
		}
		ref := c.lookup(href)
		if ref == nil || !ref.is("filter") {
			// A reference to nothing, or to something else, is ignored.
			return true
		}
		if c.active[ref] {
			// The element is drawn by an feImage of this very filter:
			// like resvg, drop the filter that closes the cycle, here and
			// wherever else the element is drawn.
			if c.noFilter == nil {
				c.noFilter = map[*Element]bool{}
			}
			c.noFilter[e] = true
			return true
		}
		f, ok := c.filterElement(ref, bbox)
		if !ok {
			invalid = true
			continue
		}
		out = append(out, f)
		box, drawn, measured = f.Rect, true, true
	}
	if c.noFilter[e] {
		return true // found to be cyclic while resolving
	}
	if len(out) == 0 && invalid {
		return false
	}
	g.Filters = out
	return true
}

// filterFunction parses a CSS filter function into a function that
// builds its filter for input that stays inside a box. Filter functions
// have no filter region, so the one they get here is large enough never
// to clip: the box, grown by what the function spreads or moves.
func (c *conv) filterFunction(v css.Value, s *cascade.Style) (func(box gfx.Rect) *Filter, bool) {
	var args []css.Value
	for _, a := range v.Children {
		if a.Type != css.Whitespace && a.Type != css.Comma {
			args = append(args, a)
		}
	}
	name := strings.ToLower(v.Value)
	// amount reads the optional number or percentage argument.
	amount := func(def float64, clamp bool) (float64, bool) {
		if len(args) == 0 {
			return def, true
		}
		if len(args) != 1 {
			return 0, false
		}
		var f float64
		switch args[0].Type {
		case css.Number:
			f = args[0].Num
		case css.Percentage:
			f = args[0].Num / 100
		default:
			return 0, false
		}
		if f < 0 {
			return 0, false
		}
		if clamp {
			f = math.Min(f, 1)
		}
		return f, true
	}
	// one makes a filter of one op whose result stays inside grow(box).
	one := func(op fg.Op, grow func(box gfx.Rect) gfx.Rect) func(gfx.Rect) *Filter {
		if grow == nil {
			grow = func(box gfx.Rect) gfx.Rect { return box }
		}
		return func(box gfx.Rect) *Filter {
			f := &Filter{grow: grow, Graph: &fg.Graph{Nodes: []fg.Node{{Op: op, In: fg.Input{Kind: fg.SourceGraphic}}}}}
			f.moveTo(box)
			return f
		}
	}
	linear := func(slope, intercept float64) fg.Transfer {
		return fg.Transfer{Type: fg.Linear, Slope: slope, Intercept: intercept}
	}
	switch name {
	case "blur":
		sd := 0.0
		if len(args) > 1 {
			return nil, false
		}
		if len(args) == 1 {
			l, ok := c.lengthOf(args[0], s, axisOther)
			if !ok || l < 0 || args[0].Type == css.Percentage {
				return nil, false
			}
			sd = l
		}
		return one(fg.GaussianBlur{StdDevX: sd, StdDevY: sd}, func(box gfx.Rect) gfx.Rect { return growRect(box, 3*sd) }), true
	case "drop-shadow":
		col := c.currentColor(s)
		var lens []float64
		for _, a := range args {
			if l, ok := c.lengthOf(a, s, axisOther); ok && a.Type != css.Percentage {
				lens = append(lens, l)
				continue
			}
			if k, ok := c.color(a, s); ok {
				col = k
				continue
			}
			return nil, false
		}
		if len(lens) < 2 || len(lens) > 3 {
			return nil, false
		}
		sd := 0.0
		if len(lens) == 3 {
			if lens[2] < 0 {
				return nil, false
			}
			sd = lens[2]
		}
		return one(fg.DropShadow{DX: lens[0], DY: lens[1], StdDevX: sd, StdDevY: sd, Color: col}, func(box gfx.Rect) gfx.Rect {
			sh := growRect(box, 3*sd)
			sh.X += lens[0]
			sh.Y += lens[1]
			return unionRect(box, sh)
		}), true
	case "brightness":
		a, ok := amount(1, false)
		t := linear(a, 0)
		return one(fg.ComponentTransfer{R: t, G: t, B: t}, nil), ok
	case "contrast":
		a, ok := amount(1, false)
		t := linear(a, 0.5-0.5*a)
		return one(fg.ComponentTransfer{R: t, G: t, B: t}, nil), ok
	case "grayscale":
		a, ok := amount(1, true)
		return one(grayscale(a), nil), ok
	case "sepia":
		a, ok := amount(1, true)
		return one(sepia(a), nil), ok
	case "saturate":
		a, ok := amount(1, false)
		return one(fg.Saturate(a), nil), ok
	case "hue-rotate":
		deg := 0.0
		if len(args) > 1 {
			return nil, false
		}
		if len(args) == 1 {
			d, ok := angleDeg(args[0])
			if !ok {
				return nil, false
			}
			deg = d
		}
		return one(fg.HueRotate(deg), nil), true
	case "invert":
		a, ok := amount(1, true)
		t := fg.Transfer{Type: fg.Table, Table: []float64{a, 1 - a}}
		return one(fg.ComponentTransfer{R: t, G: t, B: t}, nil), ok
	case "opacity":
		a, ok := amount(1, true)
		return one(fg.ComponentTransfer{A: fg.Transfer{Type: fg.Table, Table: []float64{0, a}}}, nil), ok
	}
	return nil, false
}

// angleDeg reads an angle in degrees; a bare 0 is allowed.
func angleDeg(v css.Value) (float64, bool) {
	switch {
	case v.Type == css.Number && v.Num == 0:
		return 0, true
	case v.Type != css.Dimension:
		return 0, false
	}
	switch strings.ToLower(v.Unit) {
	case "deg":
		return v.Num, true
	case "rad":
		return v.Num * 180 / math.Pi, true
	case "grad":
		return v.Num * 0.9, true
	case "turn":
		return v.Num * 360, true
	}
	return 0, false
}

// grayscale and sepia are the matrices of Filter Effects 1, section 13.
func grayscale(a float64) fg.ColorMatrix {
	b := 1 - a
	return fg.ColorMatrix{Matrix: [20]float64{
		0.2126 + 0.7874*b, 0.7152 - 0.7152*b, 0.0722 - 0.0722*b, 0, 0,
		0.2126 - 0.2126*b, 0.7152 + 0.2848*b, 0.0722 - 0.0722*b, 0, 0,
		0.2126 - 0.2126*b, 0.7152 - 0.7152*b, 0.0722 + 0.9278*b, 0, 0,
		0, 0, 0, 1, 0,
	}}
}

func sepia(a float64) fg.ColorMatrix {
	b := 1 - a
	return fg.ColorMatrix{Matrix: [20]float64{
		0.393 + 0.607*b, 0.769 - 0.769*b, 0.189 - 0.189*b, 0, 0,
		0.349 - 0.349*b, 0.686 + 0.314*b, 0.168 - 0.168*b, 0, 0,
		0.272 - 0.272*b, 0.534 - 0.534*b, 0.131 + 0.869*b, 0, 0,
		0, 0, 0, 1, 0,
	}}
}

// filterElement resolves a <filter> element for content with the
// given bounding box (ok false for an empty one).
func (c *conv) filterElement(e *Element, bbox func() (gfx.Rect, bool)) (*Filter, bool) {
	if c.active[e] {
		return nil, false
	}
	c.active[e] = true
	defer delete(c.active, e)
	chain := c.hrefChain(e, "filter")
	attr := func(name string) (string, bool) {
		v, _, ok := chainAttr(chain, name)
		return v, ok
	}
	units, uok := attr("filterUnits")
	bboxUnits := unitsBBox(units, uok, true)
	punits, pok := attr("primitiveUnits")
	primBBox := unitsBBox(punits, pok, false)
	var box gfx.Rect
	if bboxUnits || primBBox {
		b, ok := bbox()
		if !ok {
			return nil, false
		}
		box = b
	}
	s := c.docStyle(e)
	// The filter region.
	coord := func(name string, ax axis, def float64) float64 {
		v, ok := attr(name)
		f := def
		if ok {
			vs := css.TrimWhitespace(css.ParseComponentValues(v))
			if len(vs) == 1 {
				if bboxUnits {
					switch vs[0].Type {
					case css.Number:
						f = vs[0].Num
					case css.Percentage:
						f = vs[0].Num / 100
					}
				} else if l, ok := c.lengthOf(vs[0], s, ax); ok {
					f = l
				}
			}
		}
		return f
	}
	var r gfx.Rect
	if bboxUnits {
		r = gfx.Rect{X: coord("x", axisX, -0.1), Y: coord("y", axisY, -0.1), W: coord("width", axisX, 1.2), H: coord("height", axisY, 1.2)}
		r = gfx.Rect{X: box.X + r.X*box.W, Y: box.Y + r.Y*box.H, W: r.W * box.W, H: r.H * box.H}
	} else {
		vp := c.viewport()
		r = gfx.Rect{X: coord("x", axisX, -0.1*vp.W), Y: coord("y", axisY, -0.1*vp.H), W: coord("width", axisX, 1.2*vp.W), H: coord("height", axisY, 1.2*vp.H)}
	}
	if !(r.W > 0 && r.H > 0) || math.IsInf(r.W, 0) || math.IsInf(r.H, 0) {
		return nil, false
	}
	// The primitives come from the first filter in the chain that has
	// element children.
	var prims *Element
	for _, f := range chain {
		// Each use converts the filter again: charge for its size so
		// that a big filter referenced many times stays in budget.
		if !c.spendN(c.filterCost(f)) {
			return nil, false
		}
		for _, ch := range f.Children {
			if ch.Space == NS {
				prims = f
				break
			}
		}
		if prims != nil {
			break
		}
	}
	if prims == nil {
		return nil, false
	}
	pc := &primConv{c: c, bbox: box, primBBox: primBBox, region: r}
	graph := &fg.Graph{Region: r}
	for _, ch := range prims.Children {
		if ch.Space != NS || !strings.HasPrefix(ch.Name, "fe") {
			continue
		}
		if len(graph.Nodes) >= maxFilterPrimitives || !c.spend() {
			return nil, false
		}
		pc.index = len(graph.Nodes)
		n, ok := pc.node(ch)
		if !ok {
			continue
		}
		if n.Subregion.W < 0 || n.Subregion.H < 0 {
			// A negative subregion size is an error, which makes the
			// filter, and so the element, not render.
			return nil, false
		}
		graph.Nodes = append(graph.Nodes, n)
		pc.results = append(pc.results, attrOr(ch, "result", ""))
	}
	if len(graph.Nodes) == 0 {
		return nil, false
	}
	return &Filter{ID: e.ID(), Rect: r, Graph: graph, images: pc.images}, true
}

// primConv converts the primitives of one filter.
type primConv struct {
	c        *conv
	bbox     gfx.Rect // the element's bounding box, for objectBoundingBox
	primBBox bool     // primitiveUnits="objectBoundingBox"
	region   gfx.Rect
	results  []string
	// images collects feImage element content by node index; index is
	// the index of the node being converted.
	images map[int]Node
	index  int
}

func attrOr(e *Element, name, def string) string {
	if v, ok := e.attr(name); ok {
		return strings.TrimSpace(v)
	}
	return def
}

// numbers parses a list of numbers separated by spaces or commas.
func numbers(e *Element, name string) ([]float64, bool) {
	v, ok := e.attr(name)
	if !ok {
		return nil, false
	}
	ns, ok := parseNumbers(v)
	if !ok {
		return nil, false
	}
	return ns, true
}

// number reads one number attribute with a default.
func number(e *Element, name string, def float64) float64 {
	v, ok := e.attr(name)
	if !ok {
		return def
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return def
	}
	return f
}

// numberPair reads a number-optional-number attribute.
func numberPair(e *Element, name string, def float64) (float64, float64, bool) {
	ns, ok := numbers(e, name)
	if !ok {
		return def, def, true
	}
	switch len(ns) {
	case 1:
		return ns[0], ns[0], true
	case 2:
		return ns[0], ns[1], true
	}
	return def, def, false
}

// input resolves an in or in2 attribute.
func (pc *primConv) input(e *Element, name string) fg.Input {
	v, ok := e.attr(name)
	if !ok {
		return fg.Input{}
	}
	switch v = strings.TrimSpace(v); v {
	case "":
		return fg.Input{}
	case "SourceGraphic":
		return fg.Input{Kind: fg.SourceGraphic}
	case "SourceAlpha":
		return fg.Input{Kind: fg.SourceAlpha}
	case "BackgroundImage", "BackgroundAlpha", "FillPaint", "StrokePaint":
		// Not supported by browsers; resvg uses SourceGraphic.
		return fg.Input{Kind: fg.SourceGraphic}
	}
	for _, r := range pc.results {
		if r == v {
			return fg.Input{Kind: fg.Named, Name: v}
		}
	}
	return fg.Input{}
}

// scale is the size of one primitive unit along each axis.
func (pc *primConv) scale() (float64, float64) {
	if pc.primBBox {
		return pc.bbox.W, pc.bbox.H
	}
	return 1, 1
}

// subregion reads x, y, width and height; NaN for those not given.
func (pc *primConv) subregion(e *Element) gfx.Rect {
	nan := math.NaN()
	r := gfx.Rect{X: nan, Y: nan, W: nan, H: nan}
	s := pc.c.docStyle(e)
	read := func(name string, ax axis) float64 {
		v, ok := e.attr(name)
		if !ok {
			return nan
		}
		vs := css.TrimWhitespace(css.ParseComponentValues(v))
		if len(vs) != 1 {
			return nan
		}
		if pc.primBBox {
			switch vs[0].Type {
			case css.Number:
				return vs[0].Num
			case css.Percentage:
				return vs[0].Num / 100
			}
			return nan
		}
		if l, ok := pc.c.lengthOf(vs[0], s, ax); ok {
			return l
		}
		return nan
	}
	r.X, r.Y, r.W, r.H = read("x", axisX), read("y", axisY), read("width", axisX), read("height", axisY)
	if pc.primBBox {
		b := pc.bbox
		r.X = b.X + r.X*b.W
		r.Y = b.Y + r.Y*b.H
		r.W *= b.W
		r.H *= b.H
	}
	return r
}

// color reads a colour property with its opacity property.
func (pc *primConv) color(s *cascade.Style, prop, opacity string, def gfx.Color) gfx.Color {
	col := def
	if v := css.TrimWhitespace(s.Value(prop)); len(v) == 1 {
		if k, ok := pc.c.color(v[0], s); ok {
			col = k
		}
	}
	if opacity != "" {
		col = withOpacity(col, unitValue(s, opacity))
	}
	return col
}

// transparentNode is the op a malformed primitive becomes: transparent
// black over its input's subregion.
func transparentNode() fg.Op { return fg.ColorMatrix{} }

// filterCost is the budget a filter element's conversion takes beyond
// one node per primitive: its children and their children, and one
// node per 256 bytes of their attributes, counting 16 bytes more for
// each attribute.
func (c *conv) filterCost(f *Element) int {
	if n, ok := c.filterCosts[f]; ok {
		return n
	}
	n, bytes := len(f.Children), attrBytes(f)
	for _, ch := range f.Children {
		n += len(ch.Children)
		bytes += attrBytes(ch)
		for _, gc := range ch.Children {
			bytes += attrBytes(gc)
		}
	}
	n += bytes / repeatBytes
	if c.filterCosts == nil {
		c.filterCosts = map[*Element]int{}
	}
	c.filterCosts[f] = n
	return n
}

// node converts one primitive element.
func (pc *primConv) node(e *Element) (fg.Node, bool) {
	s := pc.c.docStyle(e)
	n := fg.Node{
		In:        pc.input(e, "in"),
		In2:       pc.input(e, "in2"),
		Result:    attrOr(e, "result", ""),
		Subregion: pc.subregion(e),
		LinearRGB: ident(s, "color-interpolation-filters") != "srgb",
	}
	kx, ky := pc.scale()
	switch e.Name {
	case "feGaussianBlur":
		x, y, ok := numberPair(e, "stdDeviation", 0)
		if !ok {
			x, y = 0, 0
		}
		n.Op = fg.GaussianBlur{StdDevX: x * kx, StdDevY: y * ky}
	case "feOffset":
		n.Op = fg.Offset{DX: number(e, "dx", 0) * kx, DY: number(e, "dy", 0) * ky}
	case "feFlood":
		n.Op = fg.Flood{Color: pc.color(s, "flood-color", "flood-opacity", gfx.RGB(0, 0, 0))}
	case "feDropShadow":
		x, y, ok := numberPair(e, "stdDeviation", 2)
		if !ok {
			x, y = 2, 2
		}
		n.Op = fg.DropShadow{DX: number(e, "dx", 2) * kx, DY: number(e, "dy", 2) * ky, StdDevX: x * kx, StdDevY: y * ky,
			Color: pc.color(s, "flood-color", "flood-opacity", gfx.RGB(0, 0, 0))}
	case "feComposite":
		op := fg.Composite{}
		switch attrOr(e, "operator", "over") {
		case "in":
			op.Operator = fg.CompositeIn
		case "out":
			op.Operator = fg.CompositeOut
		case "atop":
			op.Operator = fg.CompositeAtop
		case "xor":
			op.Operator = fg.CompositeXor
		case "lighter":
			op.Operator = fg.CompositeLighter
		case "arithmetic":
			op.Operator = fg.CompositeArithmetic
			op.K1, op.K2, op.K3, op.K4 = number(e, "k1", 0), number(e, "k2", 0), number(e, "k3", 0), number(e, "k4", 0)
		}
		n.Op = op
	case "feMerge":
		var ins []fg.Input
		for _, ch := range e.Children {
			if ch.Space == NS && ch.Name == "feMergeNode" {
				ins = append(ins, pc.input(ch, "in"))
				if len(ins) > maxFilterPrimitives {
					return n, false
				}
			}
		}
		n.Op = fg.Merge{Inputs: ins}
	case "feBlend":
		mode := gfx.SrcOver
		if m, ok := blendModes[attrOr(e, "mode", "normal")]; ok && m != gfx.Plus {
			mode = m
		}
		n.Op = fg.Blend{Mode: mode}
	case "feColorMatrix":
		n.Op = colorMatrix(e)
	case "feComponentTransfer":
		var op fg.ComponentTransfer
		for _, ch := range e.Children {
			if ch.Space != NS {
				continue
			}
			t, ok := transferFunc(ch)
			if !ok {
				continue
			}
			switch ch.Name {
			case "feFuncR":
				op.R = t
			case "feFuncG":
				op.G = t
			case "feFuncB":
				op.B = t
			case "feFuncA":
				op.A = t
			}
		}
		n.Op = op
	case "feTile":
		n.Op = fg.Tile{}
	case "feImage":
		n.Op = pc.image(e, n.Subregion)
	case "feMorphology":
		x, y, ok := numberPair(e, "radius", 0)
		if !ok {
			x, y = 0, 0
		}
		n.Op = fg.Morphology{Dilate: attrOr(e, "operator", "erode") == "dilate", RadiusX: x * kx, RadiusY: y * ky}
	case "feTurbulence":
		fx, fy, ok := numberPair(e, "baseFrequency", 0)
		if !ok {
			fx, fy = 0, 0
		}
		n.Op = fg.Turbulence{
			BaseFreqX: fx, BaseFreqY: fy,
			Octaves: octaves(number(e, "numOctaves", 1)),
			Seed:    number(e, "seed", 0),
			Stitch:  attrOr(e, "stitchTiles", "") == "stitch",
			Fractal: attrOr(e, "type", "turbulence") == "fractalNoise",
		}
	case "feDisplacementMap":
		ch := func(name string) fg.Channel {
			switch attrOr(e, name, "A") {
			case "R":
				return fg.ChannelR
			case "G":
				return fg.ChannelG
			case "B":
				return fg.ChannelB
			}
			return fg.ChannelA
		}
		n.Op = fg.DisplacementMap{Scale: number(e, "scale", 0) * (kx + ky) / 2, XChannel: ch("xChannelSelector"), YChannel: ch("yChannelSelector")}
	case "feConvolveMatrix":
		n.Op = convolve(e)
	case "feDiffuseLighting", "feSpecularLighting":
		lt, ok := pc.light(e)
		if !ok {
			n.Op = transparentNode()
			break
		}
		col := pc.color(s, "lighting-color", "", gfx.RGB(255, 255, 255))
		ss := number(e, "surfaceScale", 1)
		if e.Name == "feDiffuseLighting" {
			n.Op = fg.DiffuseLighting{SurfaceScale: ss, Diffuse: number(e, "diffuseConstant", 1), Color: col, Light: lt}
		} else {
			n.Op = fg.SpecularLighting{SurfaceScale: ss, Specular: number(e, "specularConstant", 1), Exponent: number(e, "specularExponent", 1), Color: col, Light: lt}
		}
	default:
		return n, false
	}
	if n.Subregion == (gfx.Rect{}) {
		// An explicit empty subregion at the origin would read as "no
		// subregion" to filtergraph; a tiny shift keeps it empty.
		n.Subregion.X = math.SmallestNonzeroFloat64
	}
	return n, true
}

// octaves rounds numOctaves; a negative count is an error, for which
// the default 1 is used.
func octaves(n float64) int {
	if n < 0 {
		return 1
	}
	return int(math.Round(math.Min(n, 1e6)))
}

func colorMatrix(e *Element) fg.Op {
	vals, has := numbers(e, "values")
	switch attrOr(e, "type", "matrix") {
	case "saturate":
		if has && len(vals) > 0 {
			return fg.Saturate(vals[0])
		}
		if has {
			return fg.Saturate(1)
		}
	case "hueRotate":
		if has && len(vals) > 0 {
			return fg.HueRotate(vals[0])
		}
		if has {
			return fg.HueRotate(0)
		}
	case "luminanceToAlpha":
		return fg.LuminanceToAlpha()
	default:
		if len(vals) == 20 {
			var m fg.ColorMatrix
			copy(m.Matrix[:], vals)
			return m
		}
	}
	return fg.Saturate(1) // the identity
}

func transferFunc(e *Element) (fg.Transfer, bool) {
	switch attrOr(e, "type", "") {
	case "identity":
		return fg.Transfer{}, true
	case "table", "discrete":
		vals, _ := numbers(e, "tableValues")
		typ := fg.Table
		if attrOr(e, "type", "") == "discrete" {
			typ = fg.Discrete
		}
		return fg.Transfer{Type: typ, Table: vals}, true
	case "linear":
		return fg.Transfer{Type: fg.Linear, Slope: number(e, "slope", 1), Intercept: number(e, "intercept", 0)}, true
	case "gamma":
		return fg.Transfer{Type: fg.Gamma, Amplitude: number(e, "amplitude", 1), Exponent: number(e, "exponent", 1), Offset: number(e, "offset", 0)}, true
	}
	return fg.Transfer{}, false
}

func convolve(e *Element) fg.Op {
	ox, oy := 3, 3
	if x, y, ok := numberPair(e, "order", 3); ok && x >= 1 && y >= 1 {
		ox, oy = int(math.Min(x, 1e6)), int(math.Min(y, 1e6))
		if float64(ox) != x || float64(oy) != y {
			return fg.ConvolveMatrix{} // fractional orders are an error
		}
	} else if ok {
		return fg.ConvolveMatrix{}
	}
	op := fg.ConvolveMatrix{OrderX: ox, OrderY: oy, Bias: number(e, "bias", 0), Edge: fg.EdgeDuplicate,
		TargetX: ox / 2, TargetY: oy / 2, PreserveAlpha: attrOr(e, "preserveAlpha", "") == "true"}
	op.Kernel, _ = numbers(e, "kernelMatrix")
	// A zero divisor or a target outside the kernel is an error, for
	// which Chrome uses the default.
	op.Divisor = number(e, "divisor", 0)
	if t := number(e, "targetX", -1); t >= 0 && t < float64(ox) {
		op.TargetX = int(t)
	}
	if t := number(e, "targetY", -1); t >= 0 && t < float64(oy) {
		op.TargetY = int(t)
	}
	switch attrOr(e, "edgeMode", "duplicate") {
	case "none":
		op.Edge = fg.EdgeNone
	case "wrap":
		op.Edge = fg.EdgeWrap
	}
	return op
}

// light reads the first light source child of a lighting primitive.
func (pc *primConv) light(e *Element) (fg.Light, bool) {
	for _, ch := range e.Children {
		if ch.Space != NS {
			continue
		}
		pt := func(xn, yn, zn string) (float64, float64, float64) {
			x, y, z := number(ch, xn, 0), number(ch, yn, 0), number(ch, zn, 0)
			if pc.primBBox {
				b := pc.bbox
				x, y = b.X+x*b.W, b.Y+y*b.H
				z *= math.Sqrt((b.W*b.W + b.H*b.H) / 2)
			}
			return x, y, z
		}
		switch ch.Name {
		case "feDistantLight":
			return fg.DistantLight{Azimuth: number(ch, "azimuth", 0), Elevation: number(ch, "elevation", 0)}, true
		case "fePointLight":
			x, y, z := pt("x", "y", "z")
			return fg.PointLight{X: x, Y: y, Z: z}, true
		case "feSpotLight":
			x, y, z := pt("x", "y", "z")
			ax, ay, az := pt("pointsAtX", "pointsAtY", "pointsAtZ")
			cone := math.NaN()
			if _, ok := ch.attr("limitingConeAngle"); ok {
				cone = number(ch, "limitingConeAngle", math.NaN())
			}
			return fg.SpotLight{X: x, Y: y, Z: z, AtX: ax, AtY: ay, AtZ: az, Exponent: number(ch, "specularExponent", 1), Cone: cone}, true
		}
	}
	return nil, false
}

// image converts feImage: a reference to an element renders it, a URL
// draws the image into the subregion.
func (pc *primConv) image(e *Element, sub gfx.Rect) fg.Op {
	c := pc.c
	href, ok := e.href()
	if !ok {
		return fg.Flood{}
	}
	href = strings.TrimSpace(href)
	box := pc.region
	if !math.IsNaN(sub.X) {
		box.X = sub.X
	}
	if !math.IsNaN(sub.Y) {
		box.Y = sub.Y
	}
	if !math.IsNaN(sub.W) {
		box.W = sub.W
	}
	if !math.IsNaN(sub.H) {
		box.H = sub.H
	}
	if strings.HasPrefix(href, "#") {
		// An element is drawn as by <use>, its origin moved to the
		// subregion's corner.
		ref := c.lookup(href)
		if ref == nil || c.isAncestor(ref, e) {
			return fg.Flood{}
		}
		root := &Group{Transform: gfx.Translate(box.X, box.Y), Opacity: 1}
		c.withoutContext(func() { c.element(ref, c.docStyle(ref.parent), root) })
		if len(root.Children) == 0 {
			return fg.Flood{}
		}
		if pc.images == nil {
			pc.images = map[int]Node{}
		}
		pc.images[pc.index] = root
		return fg.Image{Draw: func(cv gfx.Canvas) { RenderNode(cv, root) }}
	}
	src := c.loadImage(href, box.W, box.H)
	if src == nil {
		return fg.Flood{}
	}
	var iw, ih float64
	if src.svg != nil {
		iw, ih = src.svg.Width, src.svg.Height
	} else {
		b := src.raster.Bounds()
		iw, ih = float64(b.Dx()), float64(b.Dy())
	}
	if iw <= 0 || ih <= 0 || box.Empty() {
		return fg.Flood{}
	}
	par := parseAspect(e)
	m := viewBoxTransform(gfx.Rect{W: iw, H: ih}, par, box.W, box.H)
	im := &Image{Box: box, View: gfx.Rect{X: box.X + m.E, Y: box.Y + m.F, W: iw * m.A, H: ih * m.D}, SVG: src.svg, Raster: src.raster, src: src}
	if par.slice {
		im.Clip = box
	}
	// Rendering swaps in a Draw that shares the renderer's budgets and
	// image cache.
	if pc.images == nil {
		pc.images = map[int]Node{}
	}
	pc.images[pc.index] = im
	return fg.Image{Draw: func(cv gfx.Canvas) { RenderNode(cv, im) }}
}
