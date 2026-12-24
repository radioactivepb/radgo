package dxf

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/cad/internal/expand"
)

// expansion collects blocks and entities for ReadOptions.Expand. Nothing
// is placed before the end of the file, when all blocks, layers and text
// styles are known.
type expansion struct {
	blocks map[string]*expand.Block // by upper-case name
	styles map[string]expand.Style  // by upper-case name
	top    expand.Block             // the ENTITIES section
	cur    *expand.Block            // the block being read, or nil to skip
	stored int                      // entities in blocks and top

	poly *oldPolyline // the POLYLINE whose VERTEX records follow
	// owner is the INSERT whose ATTRIB records follow, and attrib where the
	// item of the last of them is.
	owner  *expand.Insert
	attrib int
}

// Values of expansion.attrib that are no index.
const (
	noAttrib      = -1 // none yet
	droppedAttrib = -2 // one that does not show, or cannot be kept
)

func newExpansion() *expansion {
	return &expansion{blocks: map[string]*expand.Block{}, styles: map[string]expand.Style{}}
}

// expanded reports whether kind is one that Read keeps only with Expand.
func expanded(kind string) bool {
	switch kind {
	case "BLOCK", "INSERT", "ATTRIB", "ATTDEF", "DIMENSION", "ARC_DIMENSION", "LARGE_RADIAL_DIMENSION", "ACAD_TABLE",
		"MTEXT", "POLYLINE", "VERTEX", "LEADER", "SOLID", "TRACE", "3DFACE", "POINT":
		return true
	}
	return modeled(kind)
}

// expandable reads a record of the BLOCKS or ENTITIES section.
func (p *parser) expandable(section, kind string, rec []pair) error {
	x := p.x
	if kind != "VERTEX" {
		if err := p.endPolyline(); err != nil {
			return err
		}
	}
	owner, attrib := x.owner, x.attrib
	switch kind {
	case "ATTRIB":
		x.attrib = droppedAttrib // until it is kept
	case "MTEXT":
		// One right after an ATTRIB belongs to it.
		if x.attrib = noAttrib; attrib == noAttrib {
			owner, x.owner = nil, nil
		}
	default:
		x.owner = nil
	}
	b := &x.top
	if section == "BLOCKS" {
		switch kind {
		case "BLOCK":
			return p.block(rec)
		case "ENDBLK":
			x.cur = nil
			return nil
		}
		if b = x.cur; b == nil {
			return nil
		}
	}
	if kind == "VERTEX" { // whether it shows is up to the POLYLINE
		return p.vertex(rec)
	}
	if !drawn(kind) {
		return nil
	}
	if p.flags.paper || p.flags.hidden {
		switch kind {
		case "POLYLINE": // and its vertices
			x.poly = &oldPolyline{hidden: true}
		case "INSERT": // and its attributes
			x.owner, x.attrib = &expand.Insert{}, noAttrib
		}
		return nil
	}
	if !expanded(kind) {
		b.LeftOut.Add(p.leftOut.ID(typeName(kind)))
		return nil
	}
	for i, g := range rec {
		if g.code == 101 && kind != "MTEXT" && kind != "ATTRIB" { // an embedded object, with groups of its own
			rec = rec[:i]
			break
		}
	}

	own := rec
	if !modeled(kind) {
		own = common(rec)
	}
	st, ok, err := p.style(own)
	if err != nil || !ok {
		return err
	}
	if kind == "MTEXT" && owner != nil {
		// The text of an attribute of several lines, whose ATTRIB holds
		// only the first.
		if attrib == droppedAttrib {
			return nil
		}
		t, err := p.mtext(st, rec)
		if err != nil || t == nil {
			return err
		}
		owner.Attribs[attrib] = expand.Item{Kind: "ATTRIB", MText: t}
		return nil
	}

	var items []expand.Item
	add := func(e drawing.Entity) { items = append(items, expand.Item{Entity: e}) }
	switch kind {
	case "INSERT", "ACAD_TABLE", "DIMENSION", "ARC_DIMENSION", "LARGE_RADIAL_DIMENSION":
		in, err := p.insert(kind, st, rec)
		if err != nil {
			return err
		}
		if kind == "INSERT" { // with or without group 66
			x.owner, x.attrib = in, noAttrib
		}
		items = append(items, expand.Item{Insert: in})
	case "ATTRIB", "ATTDEF":
		it, shows, err := p.attribute(kind, section == "BLOCKS", st, rec)
		if err != nil || !shows {
			return err
		}
		if kind == "ATTRIB" && owner != nil {
			if it.Entity == nil && it.MText == nil {
				break
			}
			it.Kind = typeName(kind)
			x.attrib = len(owner.Attribs)
			owner.Attribs = append(owner.Attribs, it)
			return p.store(1)
		}
		if it.Entity != nil || it.MText != nil {
			items = append(items, it)
		}
	case "MTEXT":
		t, err := p.mtext(st, rec)
		if err != nil {
			return err
		}
		if t != nil {
			items = append(items, expand.Item{MText: t})
		}
	case "POLYLINE":
		return p.polyline(b, st, rec)
	case "LEADER":
		pl := &drawing.Polyline{Style: st}
		if pl.Vertices, err = p.points(rec); err != nil {
			return err
		}
		if len(pl.Vertices) > 1 {
			add(pl)
		}
	case "SOLID", "TRACE":
		h, err := p.solid(st, rec)
		if err != nil {
			return err
		}
		if h != nil {
			add(h)
		}
	case "3DFACE":
		es, err := p.face(st, rec)
		if err != nil {
			return err
		}
		if es == nil {
			return nil // all edges are invisible
		}
		for _, e := range es {
			add(e)
		}
	case "POINT":
		f, err := p.fields(rec, 10, 20)
		if err != nil {
			return err
		}
		at := drawing.Point{X: f[10], Y: f[20]}
		add(&drawing.Line{Style: st, P1: at, P2: at})
	default:
		if kind == "HATCH" && !solidHatch(rec) {
			break
		}
		e, err := p.readModel(kind, rec, st)
		if err != nil {
			return err
		}
		switch v := e.(type) {
		case nil:
		case *drawing.Spline:
			if len(v.ControlPoints) > 0 { // some have only the points to go through
				add(v)
			}
		case *drawing.Hatch:
			if len(v.Loops) > 0 {
				add(v)
			}
		default:
			add(e)
		}
	}
	return p.keep(b, kind, items)
}

// common returns the groups all entities have, without those of their
// type, which use some of the codes for other things. Some programs write
// all groups after the last subclass marker: then it returns the whole
// record.
func common(rec []pair) []pair {
	classes, layer := 0, false
	for i, g := range rec {
		layer = layer || g.code == 8
		if g.code == 100 {
			if classes++; classes == 2 && layer {
				return rec[:i]
			}
		}
	}
	return rec
}

// store counts entities kept until the end of the file.
func (p *parser) store(n int) error {
	if p.x.stored += n; p.x.stored > p.o.MaxEntities {
		return p.tooMany()
	}
	return nil
}

// keep adds what an entity of the given kind became to b, and counts it as
// left out if that is nothing.
func (p *parser) keep(b *expand.Block, kind string, items []expand.Item) error {
	if len(items) == 0 {
		b.LeftOut.Add(p.leftOut.ID(typeName(kind)))
	}
	for i := range items {
		items[i].Kind = typeName(kind)
	}
	b.Items = append(b.Items, items...)
	return p.store(len(items))
}

// block starts a block definition. The blocks of the model and the sheets
// are none that an INSERT names; the first of a name counts.
func (p *parser) block(rec []pair) error {
	p.x.cur = nil
	name := ""
	for _, g := range rec {
		if g.code == 2 {
			name = strings.ToUpper(p.text(g.val))
			break
		}
	}
	if err := p.store(1); err != nil {
		return err
	}
	switch strings.TrimRight(name, "0123456789") { // *Paper_Space0
	case "*MODEL_SPACE", "*PAPER_SPACE", "$MODEL_SPACE", "$PAPER_SPACE":
		return nil
	}
	if name == "" || p.x.blocks[name] != nil {
		return nil
	}
	f, err := p.fields(rec, 10, 20, 70)
	if err != nil {
		return err
	}
	if int(f[70])&4 != 0 {
		return nil // a drawing in another file: its inserts are left out
	}
	p.x.cur = &expand.Block{Base: drawing.Point{X: f[10], Y: f[20]}}
	p.x.blocks[name] = p.x.cur
	return nil
}

// insert reads an INSERT, or another entity that shows a block. One in a
// tilted plane gets no valid matrix: its block is then left out, but its
// attributes have planes of their own.
func (p *parser) insert(kind string, st drawing.Style, rec []pair) (*expand.Insert, error) {
	o, ok, err := p.extrusion(rec)
	if err != nil {
		return nil, err
	}
	in := &expand.Insert{Style: st, Cols: 1, Rows: 1}
	for _, g := range rec {
		if g.code == 2 {
			in.Block = p.text(g.val)
			break
		}
	}
	tilted := !ok || o.kind == ocsTilted
	switch kind {
	case "INSERT", "ACAD_TABLE":
		if tilted {
			return in, nil
		}
	}
	switch kind {
	case "INSERT":
		f, err := p.fields(rec, 10, 20, 30, 41, 42, 44, 45, 50, 70, 71)
		if err != nil {
			return nil, err
		}
		sx, sy := 1.0, 1.0
		if v, ok := f[41]; ok {
			sx = v
		}
		if v, ok := f[42]; ok {
			sy = v
		}
		s, c := expand.Sincos(f[50])
		in.M = frame(o.vec(c*sx, s*sx), o.vec(-s*sy, c*sy), o.pt(f[10], f[20], f[30]))
		// The steps turn with the insert, but are not scaled.
		in.Col, in.Row = o.vec(c*f[44], s*f[44]), o.vec(-s*f[45], c*f[45])
		in.Cols, in.Rows = count(f[70]), count(f[71])
	case "ACAD_TABLE":
		f, err := p.fields(rec, 10, 20, 30, 11, 21)
		if err != nil {
			return nil, err
		}
		x := drawing.Point{X: f[11], Y: f[21]} // the direction of the rows, in the world
		if l := x.Len(); l > 0 {
			x = x.Scale(1 / l)
		} else {
			x = o.vec(1, 0)
		}
		in.M = frame(x, across(x, &o), o.pt(f[10], f[20], f[30]))
	default:
		// The block of a dimension is in world coordinates, but for a copy
		// that was moved by group 12.
		f, err := p.fields(rec, 12, 22, 32)
		if err != nil {
			return nil, err
		}
		in.M = expand.Translate(o.pt(f[12], f[22], f[32]))
	}
	return in, nil
}

// count returns the number of columns or rows a group gives.
func count(f float64) int {
	if !(f > 1) {
		return 1
	}
	return int(min(f, math.MaxInt32))
}

// frame is the matrix that takes the axes to x and y and the origin to o.
func frame(x, y, o drawing.Point) expand.Matrix {
	return expand.Matrix{A: x.X, B: x.Y, C: y.X, D: y.Y, E: o.X, F: o.Y}
}

// across returns the y axis that goes with the world direction x in the
// plane of o, which is not tilted.
func across(x drawing.Point, o *ocs) drawing.Point {
	if o.kind == ocsMirror {
		return drawing.Point{X: x.Y, Y: -x.X}
	}
	return drawing.Point{X: -x.Y, Y: x.X}
}

// attribute reads an ATTRIB or ATTDEF. shows is false for one that CAD
// programs do not show; an empty item is one that the drawing cannot hold.
func (p *parser) attribute(kind string, inBlock bool, st drawing.Style, rec []pair) (it expand.Item, shows bool, err error) {
	own, inner := rec, []pair(nil)
	for i, g := range rec {
		if g.code == 101 {
			own, inner = rec[:i], rec[i+1:]
			break
		}
	}
	f, err := p.fields(own, 70)
	if err != nil {
		return it, false, err
	}
	const invisible, constant = 1, 2
	flags := int(f[70])
	if flags&invisible != 0 || (kind == "ATTDEF" && inBlock && flags&constant == 0) {
		return it, false, nil
	}
	tag := kind == "ATTDEF" && !inBlock
	if inner != nil && !tag {
		if it.MText, err = p.mtext(st, inner); err != nil || it.MText != nil {
			return it, true, err
		}
	}
	o, ok, err := p.extrusion(own)
	if err != nil || !ok {
		return it, true, err
	}
	t, err := p.textEntity(st, &o, own, 74)
	if err != nil || t == nil {
		return it, true, err
	}
	if tag {
		for _, g := range own {
			if g.code == 2 {
				t.Value = p.text(g.val)
			}
		}
	}
	it.Entity = t
	return it, true, nil
}

// mtext reads an MTEXT record, or the part of an attribute that is one. It
// returns nil for text in a tilted plane.
func (p *parser) mtext(st drawing.Style, rec []pair) (*expand.MText, error) {
	inner := []pair(nil)
	for i, g := range rec {
		if g.code == 101 { // columns, and the size drawn
			rec, inner = rec[:i], rec[i+1:]
			break
		}
	}
	for i, g := range rec {
		if g.code == 1001 { // other programs' data, which can use group 1000 only
			rec = rec[:i]
			break
		}
	}
	o, ok, err := p.extrusion(rec)
	if err != nil || !ok || o.kind == ocsTilted {
		return nil, err
	}
	f, err := p.fields(rec, 10, 20, 40, 41, 43, 44, 71, 73)
	if err != nil {
		return nil, err
	}
	t := &expand.MText{Style: st, Height: f[40], Width: f[41], Attach: int(f[71]), Spacing: f[44], Exact: f[73] == 2, Drawn: f[43]}
	x := o.vec(1, 0)
	var raw strings.Builder
	var dir [3]float64
	for _, g := range rec {
		switch g.code {
		case 1, 3:
			raw.WriteString(g.val)
		case 7:
			if s := p.text(g.val); !strings.EqualFold(s, "Standard") {
				t.TextStyle = s
			}
		case 11, 21, 31, 50:
			// The direction or the angle; the last one counts.
			v, err := p.float(g)
			if err != nil {
				return nil, err
			}
			if g.code == 50 {
				s, c := expand.Sincos(v)
				x, dir = o.vec(c, s), [3]float64{}
				continue
			}
			dir[g.code/10-1] = v
			if u, ok := unit3(dir); ok {
				x = drawing.Point{X: u[0], Y: u[1]}
			}
		}
	}
	if l := x.Len(); math.Abs(l-1) > 1e-6 {
		return nil, nil // the lines go up or down
	}
	t.M = frame(x, across(x, &o), drawing.Point{X: f[10], Y: f[20]})
	t.Value = controlCodes(p.decode(raw.String()))
	if inner != nil {
		f, err := p.fields(inner, 43, 71, 72)
		if err != nil {
			return nil, err
		}
		if f[71] == 0 || f[72] <= 1 { // one column
			t.Drawn = f[43]
		}
	}
	return t, nil
}

// points reads the points of groups 10 and 20 as vertices.
func (p *parser) points(rec []pair) ([]drawing.Vertex, error) {
	var vs []drawing.Vertex
	for _, g := range rec {
		if g.code != 10 && (g.code != 20 || len(vs) == 0) {
			continue
		}
		f, err := p.float(g)
		if err != nil {
			return nil, err
		}
		if g.code == 20 {
			vs[len(vs)-1].P.Y = f
			continue
		}
		if err := p.take(1); err != nil {
			return nil, err
		}
		vs = append(vs, drawing.Vertex{P: drawing.Point{X: f}})
	}
	return vs, nil
}

// solid reads a SOLID or TRACE, whose third and fourth corners are in the
// order of a Z.
func (p *parser) solid(st drawing.Style, rec []pair) (*drawing.Hatch, error) {
	o, ok, err := p.extrusion(rec)
	if err != nil || !ok {
		return nil, err
	}
	f, err := p.fields(rec, 10, 20, 30, 11, 21, 31, 12, 22, 32, 13, 23, 33)
	if err != nil {
		return nil, err
	}
	corners := []int{10, 11, 13, 12}
	if _, ok := f[13]; !ok || (f[13] == f[12] && f[23] == f[22]) {
		corners = []int{10, 11, 12}
	}
	if err := p.take(len(corners)); err != nil {
		return nil, err
	}
	var loop []drawing.Vertex
	for _, c := range corners {
		loop = append(loop, drawing.Vertex{P: o.pt(f[c], f[c+10], f[c+20])})
	}
	return &drawing.Hatch{Style: st, Loops: [][]drawing.Vertex{loop}}, nil
}

// face reads the visible edges of a 3DFACE, or nil if there are none.
func (p *parser) face(st drawing.Style, rec []pair) ([]drawing.Entity, error) {
	f, err := p.fields(rec, 10, 20, 30, 11, 21, 31, 12, 22, 32, 13, 23, 33, 70)
	if err != nil {
		return nil, err
	}
	if _, ok := f[13]; !ok {
		f[13], f[23], f[33] = f[12], f[22], f[32]
	}
	var es []drawing.Entity
	for i := 0; i < 4; i++ {
		a, b := 10+i, 10+(i+1)%4
		if int(f[70])&(1<<i) != 0 || (f[a] == f[b] && f[a+10] == f[b+10] && f[a+20] == f[b+20]) {
			continue
		}
		es = append(es, &drawing.Line{Style: st, P1: drawing.Point{X: f[a], Y: f[a+10]}, P2: drawing.Point{X: f[b], Y: f[b+10]}})
	}
	return es, nil
}

// oldPolyline is a POLYLINE with the vertices read so far.
type oldPolyline struct {
	hidden   bool // the vertices are read and dropped
	b        *expand.Block
	pl       *drawing.Polyline
	o        ocs
	z        float64
	flat     bool       // two-dimensional
	w        [2]float64 // the widths of vertices that have none
	first    float64    // the width at the first vertex
	tapered  bool
	vertices int
}

func (p *parser) polyline(b *expand.Block, st drawing.Style, rec []pair) error {
	f, err := p.fields(rec, 30, 40, 41, 70)
	if err != nil {
		return err
	}
	o, ok, err := p.extrusion(rec)
	if err != nil {
		return err
	}
	const closed, threeD, mesh, polyface = 1, 8, 16, 64
	flags := int(f[70])
	if !ok || flags&(mesh|polyface) != 0 {
		p.x.poly = &oldPolyline{hidden: true}
		b.LeftOut.Add(p.leftOut.ID("POLYLINE"))
		return nil
	}
	p.x.poly = &oldPolyline{b: b, pl: &drawing.Polyline{Style: st, Closed: flags&closed != 0},
		o: o, z: f[30], flat: flags&threeD == 0, w: [2]float64{f[40], f[41]}}
	return nil
}

func (p *parser) vertex(rec []pair) error {
	l := p.x.poly
	if l == nil || l.hidden {
		return nil
	}
	f, err := p.fields(rec, 10, 20, 40, 41, 42, 70)
	if err != nil {
		return err
	}
	const splineFrame = 16 // a control point: not on the curve
	if int(f[70])&splineFrame != 0 {
		return nil
	}
	if err := p.take(1); err != nil {
		return err
	}
	v := drawing.Vertex{P: drawing.Point{X: f[10], Y: f[20]}}
	if l.flat {
		v.Bulge = f[42]
		for i, w := range l.w {
			if own, ok := f[40+i]; ok {
				w = own
			}
			if l.vertices == 0 && i == 0 {
				l.first = w
			}
			l.tapered = l.tapered || w != l.first
		}
	}
	l.vertices++
	l.pl.Vertices = append(l.pl.Vertices, v)
	return nil
}

// endPolyline keeps the POLYLINE whose vertices are all read.
func (p *parser) endPolyline() error {
	l := p.x.poly
	p.x.poly = nil
	if l == nil || l.hidden {
		return nil
	}
	if !l.tapered {
		l.pl.LineWidth = max(l.first, 0)
	}
	if len(l.pl.Vertices) < 2 || (l.flat && !l.o.vertices(l.pl.Vertices, l.z)) {
		return p.keep(l.b, "POLYLINE", nil)
	}
	return p.keep(l.b, "POLYLINE", []expand.Item{{Entity: l.pl}})
}

// solidHatch reports whether a HATCH is filled with its colour.
func solidHatch(rec []pair) bool {
	for _, g := range rec {
		if g.code == 70 {
			return strings.TrimSpace(g.val) == "1"
		}
	}
	return false
}

// edges reads the edges of a HATCH boundary path, from the groups after its
// group 92, and returns them as a loop with the number of groups they
// take. The loop is nil if an edge is not a line or a circular arc, or if
// they do not join.
func (p *parser) edges(rec []pair) ([]drawing.Vertex, int, error) {
	n := 0
	for n < len(rec) && rec[n].code != 92 && rec[n].code != 97 && rec[n].code != 75 {
		n++
	}
	var paths [][]drawing.Vertex // each with its end as the last vertex
	for i := 0; i < n; {
		if rec[i].code != 72 {
			i++
			continue
		}
		kind := strings.TrimSpace(rec[i].val)
		to := i + 1
		for to < n && rec[to].code != 72 {
			to++
		}
		f, err := p.fields(rec[i:to], 10, 20, 11, 21, 40, 50, 51, 73)
		if err != nil {
			return nil, 0, err
		}
		i = to
		if err := p.take(4); err != nil {
			return nil, 0, err
		}
		at := drawing.Point{X: f[10], Y: f[20]}
		switch kind {
		case "1":
			paths = append(paths, []drawing.Vertex{{P: at}, {P: drawing.Point{X: f[11], Y: f[21]}}})
		case "2":
			paths = append(paths, arcEdge(at, f[40], f[50], f[51], f[73] != 0))
		default:
			return nil, n, nil
		}
	}
	return join(paths), n, nil
}

// arcEdge returns a circular edge. The angles of a clockwise one are
// measured clockwise.
func arcEdge(c drawing.Point, r, start, end float64, ccw bool) []drawing.Vertex {
	if math.IsInf(end-start, 0) {
		start, end = math.Mod(start, 360), math.Mod(end, 360)
	}
	sweep := end - start
	if sweep < 0 {
		sweep = math.Mod(sweep, 360) + 360
	}
	sweep = min(sweep, 360)
	sign := 1.0
	if !ccw {
		sign = -1
	}
	n := int(math.Ceil(sweep / 180))
	var vs []drawing.Vertex
	for i := 0; i <= n; i++ {
		v := drawing.Vertex{}
		s, k := expand.Sincos(sign * (start + sweep*float64(i)/float64(max(n, 1))))
		v.P = drawing.Point{X: c.X + r*k, Y: c.Y + r*s}
		if i < n {
			v.Bulge = sign * math.Tan(sweep/float64(n)*math.Pi/720)
		}
		vs = append(vs, v)
	}
	return vs
}

// join makes a ring of paths that follow each other, each in either
// direction. It returns nil when there is a gap.
func join(paths [][]drawing.Vertex) []drawing.Vertex {
	if len(paths) == 0 {
		return nil
	}
	for _, l := range paths {
		if len(l) == 0 {
			return nil
		}
	}
	lo, hi := paths[0][0].P, paths[0][0].P
	for _, l := range paths {
		for _, v := range l {
			lo = drawing.Point{X: min(lo.X, v.P.X), Y: min(lo.Y, v.P.Y)}
			hi = drawing.Point{X: max(hi.X, v.P.X), Y: max(hi.Y, v.P.Y)}
		}
	}
	gap := lo.Dist(hi) / 1000 // more than programs round, less than shows
	near := func(p drawing.Point, l []drawing.Vertex) float64 {
		return min(p.Dist(l[0].P), p.Dist(l[len(l)-1].P))
	}
	ends := func(l []drawing.Vertex) (a, b drawing.Point) { return l[0].P, l[len(l)-1].P }
	if len(paths) > 1 {
		if a, b := ends(paths[0]); near(a, paths[1]) < near(b, paths[1]) {
			reverse(paths[0])
		}
	}
	var loop []drawing.Vertex
	first, at := ends(paths[0])
	loop = append(loop, paths[0][:len(paths[0])-1]...)
	for _, l := range paths[1:] {
		if a, b := ends(l); at.Dist(b) < at.Dist(a) {
			reverse(l)
		}
		a, b := ends(l)
		if !(at.Dist(a) <= gap) {
			return nil
		}
		loop = append(loop, l[:len(l)-1]...)
		at = b
	}
	if !(at.Dist(first) <= gap) {
		return nil
	}
	return loop
}

// reverse turns a path round, in place.
func reverse(l []drawing.Vertex) {
	for i, j := 0, len(l)-1; i < j; i, j = i+1, j-1 {
		l[i].P, l[j].P = l[j].P, l[i].P
	}
	for i, j := 0, len(l)-2; i <= j; i, j = i+1, j-1 {
		l[i].Bulge, l[j].Bulge = -l[j].Bulge, -l[i].Bulge
	}
}

// shxFont reports whether a STYLE's font file is one of AutoCAD's stroke
// fonts, which it also names without the .shx.
func shxFont(file string) bool {
	file = strings.ToLower(file)
	return strings.HasSuffix(file, ".shx") || (file != "" && !strings.Contains(file, "."))
}

// finishExpansion places the blocks and gives the drawing its entities.
func (p *parser) finishExpansion() error {
	if p.x == nil {
		return nil
	}
	if err := p.endPolyline(); err != nil {
		return err
	}
	layers := make(map[string]*drawing.Layer, len(p.d.Layers))
	for i := range p.d.Layers {
		l := &p.d.Layers[i]
		if n := strings.ToUpper(l.Name); layers[n] == nil {
			layers[n] = l
		}
	}
	x := expand.Expander{Blocks: p.x.blocks, Layers: layers, Styles: p.x.styles,
		MaxEntities: p.o.MaxEntities, MaxVertices: p.budget, LeftOut: &p.leftOut}
	es, err := x.Run(&p.x.top)
	switch {
	case errors.Is(err, expand.ErrEntities):
		return fmt.Errorf("%w: more than %d entities with the copies of blocks", ErrTooLarge, p.o.MaxEntities)
	case errors.Is(err, expand.ErrVertices):
		return fmt.Errorf("%w: more than %d vertices with the copies of blocks", ErrTooLarge, p.o.MaxVertices)
	}
	p.d.Entities = es
	return err
}
