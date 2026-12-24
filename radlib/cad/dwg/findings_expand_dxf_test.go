package dwg

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/cad/internal/expand"
)

// This file compares what ReadOptions.Expand takes from the fields of each
// INSERT, DIMENSION, MTEXT and so on with the DXF record of the same handle,
// in every block. TestExpandSamplesMatchDXF compares the entities in the end,
// but cad/dxf's Read uses the same packages for planes and blocks; this has
// its own DXF parser and its own arithmetic.

type vec3 [3]float64

func (a vec3) cross(b vec3) vec3 {
	return vec3{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}

func (a vec3) unit() vec3 {
	l := math.Sqrt(a[0]*a[0] + a[1]*a[1] + a[2]*a[2])
	return vec3{a[0] / l, a[1] / l, a[2] / l}
}

// axes are the axes of the object coordinate system of the extrusion of r, by
// the arbitrary axis algorithm of the DXF Reference.
func (r *dxfRec) axes() (x, y, z vec3) {
	z = vec3{r.num(210, 0), r.num(220, 0), r.num(230, 1)}.unit()
	x = vec3{0, 0, 1}.cross(z)
	if math.Abs(z[0]) < 1.0/64 && math.Abs(z[1]) < 1.0/64 {
		x = vec3{0, 1, 0}.cross(z)
	}
	x = x.unit()
	return x, z.cross(x).unit(), z
}

// world is a point of the object coordinate system of r from above.
func (r *dxfRec) world(a, b, c float64) (float64, float64) {
	x, y, z := r.axes()
	return a*x[0] + b*y[0] + c*z[0], a*x[1] + b*y[1] + c*z[1]
}

func (r *dxfRec) tilted() bool {
	_, _, z := r.axes()
	return math.Abs(z[0]) > 1e-9 || math.Abs(z[1]) > 1e-9
}

// near is for values that were worked out: 1e-9 of their size.
func near(a, b, size float64) bool { return math.Abs(a-b) <= 1e-9*max(math.Abs(size), math.Abs(b), 1) }

func (d *diffs) at(kind string, h uint64, got drawing.Point, x, y float64) {
	if !near(got.X, x, y) || !near(got.Y, y, x) {
		d.add(kind, "%X: DWG %v, DXF %v %v", h, got, x, y)
	}
}

func (d *diffs) str(kind string, h uint64, got, want string) {
	if got != want {
		d.add(kind, "%X: DWG %.90q, DXF %.90q", h, got, want)
	}
}

func styleName(r *dxfRec) string {
	if s, ok := r.first(7); ok && !strings.EqualFold(dxfText(s), "Standard") {
		return dxfText(s)
	}
	return ""
}

// ownText is the TEXT part of r, from group 1 and so on, in the plane of r.
func checkExpandText(kind string, h uint64, e drawing.Entity, r *dxfRec, value string, d *diffs) {
	t, ok := e.(*drawing.Text)
	if !ok {
		d.add(kind+" is no text", "%X: %T", h, e)
		return
	}
	d.str(kind+" value", h, t.Value, value)
	d.str(kind+" style", h, strings.ToUpper(t.TextStyle), strings.ToUpper(styleName(r)))
	d.num(kind+" height", h, t.Height, r.num(40, 0))
	d.num(kind+" width factor", h, t.WidthScale, r.num(41, 1))
	if _, _, z := r.axes(); z[2] < 0 { // mirrored: another end is the start
		return
	}
	x, y := r.world(r.num(10, 0), r.num(20, 0), r.num(30, 0))
	d.at(kind+" insert", h, t.Insert, x, y)
	v := int(r.num(74, 0))
	if r.typ == "TEXT" {
		v = int(r.num(73, 0))
	}
	if int(t.HAlign) != int(r.num(72, 0)) || int(t.VAlign) != v {
		d.add(kind+" alignment", "%X: DWG %d %d, DXF %v %d", h, t.HAlign, t.VAlign, r.num(72, 0), v)
	}
	if t.HAlign != 0 || t.VAlign != 0 {
		x, y := r.world(r.num(11, 0), r.num(21, 0), r.num(31, 0))
		d.at(kind+" align point", h, t.Align, x, y)
	}
	if !eqAngle(t.Rotation, r.num(50, 0)) || !eqAngle(t.Oblique, r.num(51, 0)) {
		d.add(kind+" angles", "%X: DWG %v %v, DXF %v %v", h, t.Rotation, t.Oblique, r.num(50, 0), r.num(51, 0))
	}
}

// before cuts r off at the first tag that p holds for.
func (r *dxfRec) before(p func(t dxfTag) bool) *dxfRec {
	c := *r
	if i := slices.IndexFunc(r.tags, p); i >= 0 {
		c.tags = r.tags[:i]
	}
	return &c
}

func (r *dxfRec) plain(xs, ys []float64, zs []float64) (ps []drawing.Point) {
	for i := range xs {
		z := 0.0
		if i < len(zs) {
			z = zs[i]
		}
		x, y := r.world(xs[i], ys[i], z)
		ps = append(ps, drawing.Point{X: x, Y: y})
	}
	return ps
}

func checkVertices(kind string, h uint64, got []drawing.Vertex, want []drawing.Point, d *diffs) {
	if len(got) != len(want) {
		d.add(kind+" points", "%X: DWG %d, DXF %d", h, len(got), len(want))
		return
	}
	for i, p := range want {
		d.at(kind+" point", h, got[i].P, p.X, p.Y)
	}
}

// checkEdges checks the loops of a HATCH bounded by edges: the start, the end
// and, for an arc, the middle of each edge are on the loop.
func checkEdges(h uint64, e *drawing.Hatch, r *dxfRec, d *diffs) {
	loop, edges := -1, 0
	at := 0
	next := func(code int) float64 { // the value of the next tag with the code
		for at < len(r.tags) && r.tags[at].code != code {
			at++
		}
		if at == len(r.tags) {
			return math.NaN()
		}
		at++
		return dxfNum(r.tags[at-1].val)
	}
	for at < len(r.tags) && r.tags[at].code != 75 {
		switch t := r.tags[at]; {
		case t.code == 92:
			loop++
			at++
			if edges = 0; int(dxfNum(t.val))&2 == 0 {
				edges = int(next(93))
			}
			continue
		case t.code != 72 || edges == 0 || loop >= len(e.Loops):
			at++
			continue
		}
		edges--
		var ps []drawing.Point
		kind := int(next(72))
		switch kind {
		case 1:
			ps = append(ps, drawing.Point{X: next(10), Y: next(20)}, drawing.Point{X: next(11), Y: next(21)})
		case 2:
			c, rad, a1, a2 := drawing.Point{X: next(10), Y: next(20)}, next(40), next(50), next(51)
			sign := 1.0
			if next(73) == 0 {
				sign = -1
			}
			if a2 < a1 {
				a2 += 360
			}
			for _, a := range []float64{a1, (a1 + a2) / 2, a2} {
				s, k := math.Sincos(sign * a * math.Pi / 180)
				ps = append(ps, drawing.Point{X: c.X + rad*k, Y: c.Y + rad*s})
			}
		default:
			d.add("HATCH edge kept", "%X: kind %d", h, kind)
			return
		}
		l := e.Loops[loop]
		size := 0.0
		for _, v := range l {
			size = max(size, l[0].P.Dist(v.P))
		}
		for _, p := range ps {
			best := math.Inf(1)
			for i, v := range l {
				best = min(best, distTo(p, v.P, l[(i+1)%len(l)].P, v.Bulge))
			}
			if best > 2e-3*size {
				d.add("HATCH edge", "%X: loop %d, %v is %v from it", h, loop, p, best)
			}
		}
	}
	if loop+1 != len(e.Loops) {
		d.add("HATCH loops", "%X: DWG %d, DXF %d", h, len(e.Loops), loop+1)
	}
}

// distTo is the distance of p from the segment from a to b with a bulge.
func distTo(p, a, b drawing.Point, bulge float64) float64 {
	best := math.Inf(1)
	chord := b.Sub(a)
	if bulge == 0 {
		t := 0.0
		if l := chord.Dot(chord); l > 0 {
			t = min(max(p.Sub(a).Dot(chord)/l, 0), 1)
		}
		return p.Dist(a.Add(chord.Scale(t)))
	}
	c := a.Add(chord.Scale(0.5)).Add(drawing.Point{X: -chord.Y, Y: chord.X}.Scale((1 - bulge*bulge) / (4 * bulge)))
	a0, sweep := math.Atan2(a.Y-c.Y, a.X-c.X), 4*math.Atan(bulge)
	for i := range 2001 {
		s, k := math.Sincos(a0 + sweep*float64(i)/2000)
		best = min(best, p.Dist(drawing.Point{X: c.X + a.Dist(c)*k, Y: c.Y + a.Dist(c)*s}))
	}
	return best
}

// checkExpanded compares the items that x reads from o with r.
func checkExpanded(x *expansion, o *rdObj, r *dxfRec, names map[uint64]string, d *diffs, stats map[string]int) {
	h, f := o.handle, x.f
	kind := r.typ
	if o.typ == typeAttrib {
		st, err := f.style(o, x.t)
		if err != nil {
			d.add("ATTRIB style", "%X: %v", h, err)
			return
		}
		it, shows, err := x.attribute(o, st, false)
		checkAttribute(kind, h, it, shows, err, r, d, stats)
		return
	}
	items, shows, err := x.entity(o, false)
	if err != nil && !errors.Is(err, ErrUnsupported) {
		d.add(kind+" fails", "%X: %v", h, err)
		return
	}
	if len(items) == 0 {
		why := ""
		switch kind {
		case "INSERT", "DIMENSION", "ACAD_TABLE", "ARC_DIMENSION", "LARGE_RADIAL_DIMENSION", "POINT", "SOLID", "TRACE", "LEADER":
			why = "?"
		case "MTEXT":
			if !r.tilted() {
				why = "?"
			}
		case "3DFACE":
			if int(r.num(70, 0))&15 != 15 {
				why = "?"
			}
		case "HATCH":
			why = "?"
			if int(r.num(70, 0)) != 1 {
				why = ""
			}
			for _, k := range r.all(72) { // also "has bulges", which is 0 or 1
				if k > 2 {
					why = ""
				}
			}
		case "POLYLINE":
			if fl := int(r.num(70, 0)); fl&(16|64) == 0 {
				why = "?"
			}
		case "ATTDEF":
			if int(r.num(70, 0))&1 == 0 {
				why = "?"
			}
		}
		stats[kind+" left out"]++
		if why != "" {
			d.add(kind+" left out without a reason", "%X: shows %v, %v", h, shows, err)
		}
		return
	}
	stats[kind]++
	switch kind {
	case "INSERT", "DIMENSION", "ACAD_TABLE", "ARC_DIMENSION", "LARGE_RADIAL_DIMENSION":
		in := items[0].Insert
		if want := dxfText(r.str(2)); in != nil {
			got, ok := names[blockHandle(in.Block)]
			if !ok || !strings.EqualFold(got, want) && !strings.HasPrefix(got, "*") {
				d.add(kind+" block", "%X: DWG %q, DXF %q", h, got, want)
			}
		}
		switch {
		case in == nil:
			d.add(kind+" is no insert", "%X", h)
		case r.tilted() && kind == "INSERT":
			if in.M.Valid() {
				d.add("INSERT in a tilted plane", "%X", h)
			}
		case kind == "INSERT":
			checkInsert(h, in, r, d)
		case kind == "ACAD_TABLE":
			x, y := r.num(10, 0), r.num(20, 0)
			d.at("ACAD_TABLE insert", h, in.M.Apply(drawing.Point{}), x, y)
			p := in.M.Apply(drawing.Point{X: 1})
			d.at("ACAD_TABLE direction", h, p.Sub(in.M.Apply(drawing.Point{})), r.num(11, 1), r.num(21, 0))
		default: // group 12 is in the plane of the dimension
			x, y := r.world(r.num(12, 0), r.num(22, 0), r.num(32, 0))
			d.at(kind+" insert", h, in.M.Apply(drawing.Point{}), x, y)
		}
	case "ATTDEF":
		checkAttribute(kind, h, items[0], shows, err, r, d, stats)
	case "MTEXT":
		checkMText(h, items[0].MText, r, d)
	case "POINT":
		l := items[0].Entity.(*drawing.Line)
		d.pt("POINT", h, l.P1, r.num(10, 0), r.num(20, 0))
	case "SOLID", "TRACE":
		ps := r.plain([]float64{r.num(10, 0), r.num(11, 0), r.num(13, 0), r.num(12, 0)},
			[]float64{r.num(20, 0), r.num(21, 0), r.num(23, 0), r.num(22, 0)}, []float64{r.num(30, 0), r.num(30, 0), r.num(30, 0), r.num(30, 0)})
		if ps[2] == ps[3] {
			ps = ps[:3]
		}
		checkVertices(kind, h, items[0].Entity.(*drawing.Hatch).Loops[0], ps, d)
	case "3DFACE":
		var c [4]drawing.Point
		var z [4]float64
		for i := range c {
			c[i], z[i] = drawing.Point{X: r.num(10+i, 0), Y: r.num(20+i, 0)}, r.num(30+i, 0)
		}
		n := 0
		for i := range c {
			k := (i + 1) % 4
			if int(r.num(70, 0))&(1<<i) != 0 || c[i] == c[k] && z[i] == z[k] {
				continue
			}
			if n < len(items) {
				l := items[n].Entity.(*drawing.Line)
				d.pt("3DFACE edge", h, l.P1, c[i].X, c[i].Y)
				d.pt("3DFACE edge", h, l.P2, c[k].X, c[k].Y)
			}
			n++
		}
		if n != len(items) {
			d.add("3DFACE edges", "%X: DWG %d, DXF %d", h, len(items), n)
		}
	case "LEADER":
		var ps []drawing.Point
		xs, ys := r.all(10), r.all(20)
		for i := range xs {
			ps = append(ps, drawing.Point{X: xs[i], Y: ys[i]})
		}
		vs := items[0].Entity.(*drawing.Polyline).Vertices
		if len(ps) == len(vs)+1 { // the hook line
			ps = slices.Delete(ps, len(ps)-2, len(ps)-1)
			stats["LEADER hook"]++
		}
		checkVertices(kind, h, vs, ps, d)
	case "POLYLINE":
		pl := items[0].Entity.(*drawing.Polyline)
		var ps []drawing.Point
		var bulge []float64
		width, same := math.NaN(), true
		for _, v := range r.subs {
			if int(v.num(70, 0))&16 != 0 {
				continue
			}
			x, y := v.num(10, 0), v.num(20, 0)
			if int(r.num(70, 0))&8 == 0 {
				x, y = r.world(x, y, r.num(30, 0))
			}
			ps, bulge = append(ps, drawing.Point{X: x, Y: y}), append(bulge, v.num(42, 0))
			for _, w := range []float64{v.num(40, r.num(40, 0)), v.num(41, r.num(41, 0))} {
				same = same && (w == width || math.IsNaN(width))
				width = w
			}
		}
		checkVertices(kind, h, pl.Vertices, ps, d)
		if _, _, z := r.axes(); len(bulge) == len(pl.Vertices) && z[2] > 0 {
			for i, b := range bulge {
				d.num("POLYLINE bulge", h, pl.Vertices[i].Bulge, b)
			}
		}
		if !same {
			width = 0
		}
		d.num("POLYLINE width", h, pl.LineWidth, width)
		if pl.Closed != (int(r.num(70, 0))&1 != 0) {
			d.add("POLYLINE closed", "%X: DWG %v", h, pl.Closed)
		}
	case "HATCH":
		if !r.tilted() && r.num(230, 1) > 0 {
			checkEdges(h, items[0].Entity.(*drawing.Hatch), r, d)
		}
	}
}

func blockHandle(s string) uint64 {
	h, _ := strconv.ParseUint(s, 16, 64)
	return h
}

func checkInsert(h uint64, in *expand.Insert, r *dxfRec, d *diffs) {
	s, c := math.Sincos(r.num(50, 0) * math.Pi / 180)
	sx, sy := r.num(41, 1), r.num(42, 1)
	o := in.M.Apply(drawing.Point{})
	x, y := r.world(r.num(10, 0), r.num(20, 0), r.num(30, 0))
	d.at("INSERT insert", h, o, x, y)
	x, y = r.world(sx*c, sx*s, 0)
	d.at("INSERT x scale and rotation", h, in.M.Apply(drawing.Point{X: 1}).Sub(o), x, y)
	x, y = r.world(-sy*s, sy*c, 0)
	d.at("INSERT y scale and rotation", h, in.M.Apply(drawing.Point{Y: 1}).Sub(o), x, y)
	if cols, rows := max(int(r.num(70, 1)), 1), max(int(r.num(71, 1)), 1); cols != in.Cols || rows != in.Rows {
		d.add("INSERT array", "%X: DWG %d %d, DXF %d %d", h, in.Cols, in.Rows, cols, rows)
	}
	if in.Cols > 1 {
		x, y = r.world(r.num(44, 0)*c, r.num(44, 0)*s, 0)
		d.at("INSERT column", h, in.Col, x, y)
	}
	if in.Rows > 1 {
		x, y = r.world(-r.num(45, 0)*s, r.num(45, 0)*c, 0)
		d.at("INSERT row", h, in.Row, x, y)
	}
}

func checkAttribute(kind string, h uint64, it expand.Item, shows bool, err error, r *dxfRec, d *diffs, stats map[string]int) {
	if err != nil {
		if !errors.Is(err, ErrUnsupported) || !r.tilted() {
			d.add(kind+" fails", "%X: %v", h, err)
		}
		return
	}
	i := slices.IndexFunc(r.tags, func(t dxfTag) bool {
		return t.code == 100 && (t.val == "AcDbAttribute" || t.val == "AcDbAttributeDefinition")
	})
	flags := 0
	if i >= 0 {
		c := dxfRec{tags: r.tags[i:]}
		flags = int(c.num(70, 0))
	} else {
		flags = int(r.num(70, 0))
	}
	if hidden := flags&1 != 0; hidden == shows {
		d.add(kind+" shows", "%X: DWG %v, DXF flags %d", h, shows, flags)
		return
	}
	if !shows {
		return
	}
	stats[kind+" text"]++
	if it.MText != nil {
		stats[kind+" of several lines"]++
		return
	}
	text := r.before(func(t dxfTag) bool { return t.code == 101 })
	value := dxfText(r.str(1))
	if kind == "ATTDEF" {
		value = dxfText(r.str(2))
	}
	c := *text
	if i := slices.IndexFunc(text.tags, func(t dxfTag) bool { return t.code == 100 && t.val == "AcDbText" }); i >= 0 {
		c.tags = text.tags[i:]
	}
	checkExpandText(kind, h, it.Entity, &c, value, d)
}

func checkMText(h uint64, t *expand.MText, r *dxfRec, d *diffs) {
	if t == nil {
		d.add("MTEXT is no text", "%X", h)
		return
	}
	c := r.before(func(t dxfTag) bool { return t.code == 101 || t.code >= 1000 })
	value := ""
	for _, g := range c.tags {
		if g.code == 1 || g.code == 3 {
			value += g.val
		}
	}
	d.str("MTEXT value", h, expandEscapes(t.Value), controlCodes(expandEscapes(strings.ReplaceAll(value, "^J", "\n"))))
	d.str("MTEXT style", h, strings.ToUpper(t.TextStyle), strings.ToUpper(styleName(c)))
	d.num("MTEXT height", h, t.Height, c.num(40, 0))
	d.num("MTEXT width", h, t.Width, c.num(41, 0))
	d.num("MTEXT attachment", h, float64(t.Attach), c.num(71, 0))
	d.num("MTEXT spacing", h, t.Spacing, c.num(44, 1))
	if t.Exact != (c.num(73, 1) == 2) {
		d.add("MTEXT spacing style", "%X: DWG %v", h, t.Exact)
	}
	x, y := c.num(10, 0), c.num(20, 0)
	o := t.M.Apply(drawing.Point{})
	d.at("MTEXT insert", h, o, x, y)
	if _, ok := c.first(11); ok {
		v := vec3{c.num(11, 0), c.num(21, 0), c.num(31, 0)}.unit()
		x, y = v[0], v[1]
	} else {
		s, k := math.Sincos(c.num(50, 0) * math.Pi / 180)
		x, y = c.world(k, s, 0)
	}
	d.at("MTEXT direction", h, t.M.Apply(drawing.Point{X: 1}).Sub(o), x, y)
}

// TestFindingsExpandDXF compares, for each DWG file under
// $DWG_SAMPLES_NEWER with a DXF file beside it, every object that Expand reads
// in every block.
func TestFindingsExpandDXF(t *testing.T) {
	dir := os.Getenv("DWG_SAMPLES_NEWER")
	if dir == "" {
		t.Skip("DWG_SAMPLES_NEWER is not set")
	}
	for _, v := range []Version{R2000, R2004, r2007, r2010, r2013, r2018} {
		files, _ := filepath.Glob(filepath.Join(dir, string(v), "*.dwg"))
		stats, kinds, exs, clean, pairs := map[string]int{}, map[string]int{}, map[string]string{}, 0, 0
		for _, name := range files {
			xb, err := os.ReadFile(strings.TrimSuffix(name, ".dwg") + ".dxf")
			if err != nil {
				continue
			}
			b, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			pairs++
			d := &diffs{msg: map[string]int{}, ex: map[string]string{}}
			expandPair(b, xb, d, stats)
			if d.n == 0 {
				clean++
			}
			for k, n := range d.msg {
				if kinds[k]++; kinds[k] <= 4 {
					exs[k] += fmt.Sprintf("\n      %s: %d x %.300s", filepath.Base(name), n, d.ex[k])
				}
			}
		}
		t.Logf("%s: %d pairs, %d without a difference, %v", v, pairs, clean, stats)
		var ks []string
		for k := range kinds {
			ks = append(ks, k)
		}
		sort.Strings(ks)
		for _, k := range ks {
			t.Logf("  %s in %d files%s", k, kinds[k], exs[k])
		}
	}
}

func expandPair(b, xb []byte, d *diffs, stats map[string]int) {
	dx, err := parseDXF(xb)
	if err != nil {
		d.add("DXF unreadable", "%v", err)
		return
	}
	lim := readLimits(&ReadOptions{Expand: true})
	f, err := parseFile(b, lim, false)
	if err != nil {
		d.add("file refused", "%v", err)
		return
	}
	f.work = math.MaxInt64
	if _, err := f.toDrawing(); err != nil {
		d.add("reading fails", "%v", err)
		return
	}
	names := map[uint64]string{}
	for h := range f.omap {
		if br, err := f.blockRecord(h); err == nil {
			names[h] = br.name
			// The base point is in the BLOCK of the same handle.
			if r := dx.byH[br.blk]; r != nil && r.typ == "BLOCK" {
				d.pt("block base", h, drawing.Point{X: br.base[0], Y: br.base[1]}, r.num(10, 0), r.num(20, 0))
				if xref := int(r.num(70, 0))&(4|8) != 0; xref != br.xref {
					d.add("block xref", "%X %q: DWG %v, DXF %v", h, br.name, br.xref, r.num(70, 0))
				}
				stats["blocks"]++
			}
		}
	}
	x := newExpansion(f, f.tab)
	for h := range f.omap {
		f.work, f.verts, f.claimed, x.stored = math.MaxInt64, f.vertsMax, nil, 0
		o, err := f.anyObj(h, -1)
		if err != nil {
			d.add("object fails", "%v", err)
			continue
		}
		r := dx.byH[h]
		if r == nil || !o.entity || !strings.EqualFold(r.typ, cmpName(o)) {
			continue
		}
		switch r.typ {
		case "INSERT", "ATTRIB", "ATTDEF", "DIMENSION", "ARC_DIMENSION", "LARGE_RADIAL_DIMENSION", "ACAD_TABLE", "MTEXT",
			"POINT", "SOLID", "TRACE", "3DFACE", "LEADER", "POLYLINE", "HATCH":
			checkExpanded(x, o, r, names, d, stats)
		}
	}
}

func cmpName(o *rdObj) string { return o.dxfName() }
