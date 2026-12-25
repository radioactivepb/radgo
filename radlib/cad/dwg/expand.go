package dwg

import (
	"cmp"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/cad/internal/expand"
	"git.radon.win/radon/radgo/radlib/cad/internal/ocs"
)

// Types that Read takes with ReadOptions.Expand only (§20.3 pp. 104-105).
const (
	typeAttrib       = 0x02
	typeAttdef       = 0x03
	typeInsert       = 0x07
	typeMinsert      = 0x08
	typeVertex3D     = 0x0B
	typeVertexFace   = 0x0E
	typePolyline3D   = 0x10
	typeDimOrdinate  = 0x14
	typeDimLinear    = 0x15
	typeDimAligned   = 0x16
	typeDimAngular3  = 0x17
	typeDimAngular2  = 0x18
	typeDimRadius    = 0x19
	typeDimDiameter  = 0x1A
	typePoint        = 0x1B
	type3DFace       = 0x1C
	typePolylineFace = 0x1D
	typePolylineMesh = 0x1E
	typeSolid        = 0x1F
	typeTrace        = 0x20
	typeMText        = 0x2C
	typeLeader       = 0x2D
)

// expansion collects the blocks and entities for ReadOptions.Expand, the
// blocks when something names them, and each once.
type expansion struct {
	f       *rdFile
	t       *tables
	leftOut expand.Tally
	blocks  map[string]*expand.Block // by blockKey
	asked   map[uint64]bool          // the blocks that were in todo
	todo    []uint64
	stored  int // entities kept until all are read
	// ids are the numbers in leftOut of the types left out, so that a long
	// name of a class is looked at once.
	ids map[int]int
}

// blockKey is the name of the block record h in expand.Insert: names need
// not differ in a DWG file, handles do.
func blockKey(h uint64) string { return strings.ToUpper(strconv.FormatUint(h, 16)) }

func newExpansion(f *rdFile, t *tables) *expansion {
	return &expansion{f: f, t: t, blocks: map[string]*expand.Block{}, asked: map[uint64]bool{}, ids: map[int]int{}}
}

// expand returns the entities of model space with everything they insert, in
// their order, and how many were left out.
func (f *rdFile) expand(ms rdBlock, t *tables, layers []drawing.Layer) ([]drawing.Entity, map[string]int, error) {
	x := newExpansion(f, t)
	top, err := x.readAll(ms)
	if err != nil {
		return nil, nil, err
	}
	run := x.expander(layers)
	// What the caller has not limited goes by the size of the file.
	e, v := expand.ForFile(f.fileSize, run.MaxEntities, run.MaxVertices)
	if f.anyEntities {
		run.MaxEntities = e
	}
	if f.anyVertices {
		run.MaxVertices = v
	}
	es, err := run.Run(top)
	switch {
	case errors.Is(err, expand.ErrEntities):
		return nil, nil, tooLarge("more than %d entities with the copies of blocks", run.MaxEntities)
	case errors.Is(err, expand.ErrVertices):
		return nil, nil, tooLarge("more than %d vertices, long strings among them, with the copies of blocks", run.MaxVertices)
	case err != nil:
		return nil, nil, err
	}
	return es, x.leftOut.Map(), nil
}

// readAll reads model space, which it returns, and every block it needs.
func (x *expansion) readAll(ms rdBlock) (*expand.Block, error) {
	top := &expand.Block{}
	if err := x.read(top, ms, 0); err != nil {
		return nil, err
	}
	for len(x.todo) > 0 {
		h := x.todo[len(x.todo)-1]
		x.todo = x.todo[:len(x.todo)-1]
		if err := x.block(h); err != nil {
			return nil, err
		}
	}
	return top, nil
}

// expander returns what places the blocks that were read. Copies count
// against MaxVertices, not against the cap that grows with the file.
func (x *expansion) expander(layers []drawing.Layer) *expand.Expander {
	lim := &x.f.lim
	return &expand.Expander{Blocks: x.blocks, Layers: expand.Layers(layers), Styles: x.t.looks,
		MaxEntities: lim.MaxEntities, MaxVertices: lim.MaxVertices - (x.f.vertsMax - x.f.verts), LeftOut: &x.leftOut}
}

// store counts things kept until everything is read.
func (x *expansion) store(n int) error {
	if x.stored += n; x.stored > x.f.lim.MaxEntities {
		return tooLarge("more than %d entities", x.f.lim.MaxEntities)
	}
	return nil
}

// ask returns the name for the block record h, and has it read.
func (x *expansion) ask(h uint64) string {
	if h != 0 && !x.asked[h] {
		x.asked[h] = true
		x.todo = append(x.todo, h)
	}
	return blockKey(h)
}

// block reads the block record h. Model space, a sheet and a drawing in
// another file are no blocks that can be placed: what shows them is left out.
func (x *expansion) block(h uint64) error {
	if err := x.store(1); err != nil {
		return err
	}
	br, err := x.f.blockRecord(h)
	if err != nil {
		return err
	}
	switch strings.TrimRight(strings.ToUpper(br.name), "0123456789") {
	case "*MODEL_SPACE", "*PAPER_SPACE":
		return nil
	}
	if br.xref {
		return nil
	}
	if !finite(br.base[:]...) {
		return formatErr("block %X: non-finite base point", h)
	}
	b := &expand.Block{Base: drawing.Point{X: br.base[0], Y: br.base[1]}}
	x.blocks[blockKey(h)] = b
	return x.read(b, br, h)
}

// read fills b with the entities of br, the block record h, or model space
// if h is 0.
func (x *expansion) read(b *expand.Block, br rdBlock, h uint64) error {
	return x.f.walk(br, func(o *rdObj) error {
		if !o.entity || h == 0 && o.mode != entMspace || h != 0 && (o.mode != entOwned || o.owner != h) {
			return formatErr("block %X: object %X: type %#x, mode %d, owner %X", h, o.handle, o.typ, o.mode, o.owner)
		}
		if o.invis&1 != 0 {
			return nil
		}
		items, shows, err := x.entity(o, h != 0)
		if err != nil && !errors.Is(err, ErrUnsupported) {
			return errAt(o, err)
		}
		if !shows {
			return nil
		}
		kind := x.kind(o)
		if len(items) == 0 {
			id, ok := x.ids[o.typ]
			if !ok {
				id = x.leftOut.ID(kind)
				x.ids[o.typ] = id
			}
			b.LeftOut.Add(id)
			return nil
		}
		for i := range items {
			items[i].Kind = kind
		}
		b.Items = append(b.Items, items...)
		return x.store(len(items))
	})
}

func errAt(o *rdObj, err error) error {
	if errors.Is(err, ErrTooLarge) {
		return err
	}
	return formatErr("entity %X: %v", o.handle, strings.TrimPrefix(err.Error(), ErrFormat.Error()+": "))
}

// dxfName is the type of o in DXF.
func (o *rdObj) dxfName() string {
	if o.typ >= 500 {
		return o.f.classes[o.typ].dxf
	}
	return typeNames[o.typ]
}

// kind is the name under which o is counted, as cad/dxf has it.
func (x *expansion) kind(o *rdObj) string {
	switch o.dxfName() {
	case "ARC_DIMENSION", "LARGE_RADIAL_DIMENSION":
		return "DIMENSION"
	}
	return x.f.typeName(o.typ)
}

// entity reads an entity of a block, or of model space, that is not
// invisible. There are no items, or an error wrapping ErrUnsupported, if the
// drawing cannot hold it; shows is false if CAD programs do not show it.
func (x *expansion) entity(o *rdObj, inBlock bool) (items []expand.Item, shows bool, err error) {
	f := x.f
	switch o.typ {
	case typeViewport, typeBlock, typeEndblk, typeSeqend, typeVertex2D, typeVertex3D, typeVertex3D + 1, typeVertex3D + 2, typeVertexFace:
		return nil, false, nil
	case typeText, typeLine, typeCircle, typeArc, typeEllipse, typeSpline, typeLwpolyline, typeHatch:
		return x.model(o)
	}
	name := o.dxfName()
	switch name {
	case "LWPOLYLINE", "HATCH": // by the number of a class
		return x.model(o)
	case "ATTDEF", "INSERT", "DIMENSION", "ARC_DIMENSION", "LARGE_RADIAL_DIMENSION", "ACAD_TABLE", "MTEXT", "POLYLINE",
		"LEADER", "SOLID", "TRACE", "3DFACE", "POINT":
	default:
		return nil, true, nil
	}
	st, err := f.style(o, x.t)
	if err != nil {
		return nil, true, err
	}
	one := func(e drawing.Entity, at plane) ([]expand.Item, bool, error) {
		if err := o.done(); err != nil {
			return nil, true, err
		}
		if e, err = project(e, at); err != nil {
			return nil, true, err
		}
		if !finiteEntity(e) {
			return nil, true, formatErr("non-finite number")
		}
		return []expand.Item{{Entity: e}}, true, nil
	}
	m, world := o.main, plane{ext: worldZ}
	switch name {
	case "INSERT", "ACAD_TABLE":
		in, err := x.insert(o, st, name == "ACAD_TABLE")
		if err != nil {
			return nil, true, err
		}
		return []expand.Item{{Insert: in}}, true, nil
	case "ATTDEF":
		it, shows, err := x.attribute(o, st, inBlock)
		if err != nil || it.Entity == nil && it.MText == nil {
			return nil, shows, err
		}
		return []expand.Item{it}, shows, nil
	case "MTEXT":
		t, err := x.mtext(o, st)
		if err == nil {
			err = o.done()
		}
		if err != nil || t == nil {
			return nil, true, err
		}
		return []expand.Item{{MText: t}}, true, nil
	case "POLYLINE":
		pl, at, err := x.polyline(o, st)
		if err != nil || pl == nil {
			return nil, true, err
		}
		return one(pl, at)
	case "LEADER": // §20.4.47 pp. 150-151
		m.bit()
		m.bs() // annotation type
		m.bs() // path type
		n := int(m.bl())
		if n < 0 || n > m.left()/6 {
			return nil, true, formatErr("LEADER of %d points", n)
		}
		if err := f.take(n); err != nil {
			return nil, true, err
		}
		pl := &drawing.Polyline{Style: st, Vertices: make([]drawing.Vertex, 0, n)}
		for i := 0; i < n && m.err == nil; i++ {
			p := m.bd3r()
			pl.Vertices = append(pl.Vertices, drawing.Vertex{P: drawing.Point{X: p[0], Y: p[1]}})
		}
		for i := 0; i < 5; i++ {
			m.bd3r() // origin, extrusion, x direction, offsets
		}
		if f.ver < r2010 { // not there later (PROVENANCE.md)
			m.bd()
			m.bd()
		}
		m.bit() // hook line
		m.bit() // arrowhead
		m.bs()
		m.bit()
		m.bit()
		o.ref(5) // annotation
		o.ref(5) // DIMSTYLE
		if n < 2 && m.err == nil {
			return nil, true, nil
		}
		return one(pl, world)
	case "SOLID", "TRACE": // §20.4.35-36 pp. 131-132: the corners in the order of a Z
		m.bt()
		at := plane{z: m.bd()}
		var c [4]drawing.Vertex
		for _, i := range []int{0, 1, 3, 2} {
			c[i].P = drawing.Point{X: m.rd(), Y: m.rd()}
		}
		at.ext = m.be()
		loop := c[:]
		if c[3] == c[2] {
			loop = c[:3]
		}
		if err := f.take(len(loop)); err != nil {
			return nil, true, err
		}
		return one(&drawing.Hatch{Style: st, Loops: [][]drawing.Vertex{loop}}, at)
	case "3DFACE":
		return x.face(o, st)
	case "POINT": // §20.4.31 p. 128
		p := m.bd3r()
		m.bt()
		m.be()
		m.bd() // the angle of the x axis
		at := drawing.Point{X: p[0], Y: p[1]}
		return one(&drawing.Line{Style: st, P1: at, P2: at}, world)
	}
	in, err := x.dimension(o, st, name) // one of the three
	if err != nil {
		return nil, true, err
	}
	return []expand.Item{{Insert: in}}, true, nil
}

// model reads an entity of a type that Read knows without Expand.
func (x *expansion) model(o *rdObj) ([]expand.Item, bool, error) {
	e, err := x.f.entity(o, x.t)
	if err != nil {
		return nil, true, err
	}
	if !finiteEntity(e) {
		return nil, true, formatErr("non-finite number")
	}
	switch e := e.(type) {
	case *drawing.Spline:
		if len(e.ControlPoints) == 0 {
			return nil, true, nil
		}
	case *drawing.Polyline: // cad/dxf keeps these, but Write takes none under two
		if len(e.Vertices) < 2 {
			return nil, true, nil
		}
	case *drawing.Hatch:
		e.Loops = slices.DeleteFunc(e.Loops, func(l []drawing.Vertex) bool { return len(l) < 2 })
		if len(e.Loops) == 0 {
			return nil, true, nil
		}
	}
	return []expand.Item{{Entity: e}}, true, nil
}

// insert reads an INSERT or MINSERT with its ATTRIBs (§20.4.9-10
// pp. 112-114), or what an ACAD_TABLE starts with (§20.4.96 pp. 221-222), which has
// the same. One in a tilted plane gets no valid matrix: its block is then left out,
// but its attributes have planes of their own.
func (x *expansion) insert(o *rdObj, st drawing.Style, table bool) (*expand.Insert, error) {
	m, f := o.main, x.f
	p := m.bd3r()
	sx, sy, sz := 1.0, 1.0, 1.0
	switch m.bb() {
	case 0:
		sx = m.rd()
		sy, sz = m.dd(sx), m.dd(sx)
	case 1:
		sy, sz = m.dd(1), m.dd(1)
	case 2:
		sx = m.rd()
		sy, sz = sx, sx
	}
	rot := deg(m.bd())
	ext := m.bd3r()
	attribs, owned := m.bit(), 0
	if attribs && f.ver >= R2004 { // the spec has it in all of them
		owned = int(m.bl())
	}
	in := &expand.Insert{Style: st, Cols: 1, Rows: 1}
	colStep, rowStep := 0.0, 0.0
	if o.typ == typeMinsert {
		in.Cols, in.Rows = max(int(m.bs()), 1), max(int(m.bs()), 1)
		colStep, rowStep = m.bd(), m.bd()
	}
	var dir [3]float64
	if table && f.ver < r2010 {
		m.bs() // flags
		dir = m.bd3r()
	}
	block := o.ref(5).h
	var list rdBlock
	if attribs {
		if f.ver >= R2004 {
			list.owned = o.owned(owned)
		} else {
			list.first, list.last = o.ref(4).h, o.ref(4).h
		}
		o.ref(3) // SEQEND
	}
	if table { // the rest of it says what its block shows
		if err := cmp.Or(m.err, o.hs.err); err != nil {
			return nil, formatErr("%v", err)
		}
	} else if err := o.done(); err != nil {
		return nil, err
	}
	if !finite(p[0], p[1], p[2], sx, sy, sz, rot, colStep, rowStep) || !finite(ext[:]...) || !finite(dir[:]...) {
		return nil, formatErr("non-finite number")
	}
	in.Block = x.ask(block)
	if cs, ok := ocs.New(ext); ok && !cs.Tilted() {
		in.M, in.Col, in.Row = cs.Insert(p[0], p[1], p[2], sx, sy, rot, colStep, rowStep)
		if table {
			d := drawing.Point{X: dir[0], Y: dir[1]}
			if l := d.Len(); l > 0 {
				d = d.Scale(1 / l)
			} else {
				s, c := expand.Sincos(rot)
				d = cs.Vec(c, s)
			}
			in.M = cs.Frame(d, cs.Point(p[0], p[1], p[2]))
		}
	}
	err := f.walk(list, func(a *rdObj) error {
		if a.typ != typeAttrib || a.mode != entOwned || a.owner != o.handle {
			return formatErr("object %X, type %#x, is no attribute of the INSERT", a.handle, a.typ)
		}
		if a.invis&1 != 0 {
			return nil
		}
		st, err := f.style(a, x.t)
		if err != nil {
			return err
		}
		it, shows, err := x.attribute(a, st, false)
		if err != nil && !errors.Is(err, ErrUnsupported) || !shows {
			return err
		}
		if it.Entity == nil && it.MText == nil {
			x.leftOut.Add("ATTRIB")
			return nil
		}
		it.Kind = "ATTRIB"
		in.Attribs = append(in.Attribs, it)
		return x.store(1)
	})
	return in, err
}

// attribute reads an ATTRIB or ATTDEF (§20.4.4-5 pp. 109-111). shows is false
// for one that CAD programs do not show; an empty item is one that the
// drawing cannot hold.
func (x *expansion) attribute(o *rdObj, st drawing.Style, inBlock bool) (it expand.Item, shows bool, err error) {
	m, f := o.main, x.f
	at := plane{ext: worldZ}
	def := o.typ == typeAttdef
	te, err := f.text(o, st, x.t, &at)
	if err != nil {
		return it, true, err
	}
	if f.ver >= r2010 {
		m.rc() // version
	}
	var mt *expand.MText
	several := f.ver >= r2018 && m.rc() > 1 // lines
	if several {
		o.embedded()
		if mt, err = x.mtext(o, st); err != nil {
			return it, true, err
		}
		if n := int(m.bs()); n > 0 {
			m.skip(n)
			o.ref(5)
			m.bs()
		}
	}
	tag := m.tv()
	m.bs() // field length
	flags := m.rc()
	if f.ver >= r2007 {
		m.bit() // locked position
	}
	if def {
		if f.ver >= r2010 {
			m.rc()
		}
		m.text() // prompt
	}
	if err := o.done(); err != nil {
		return it, true, err
	}
	const invisible, constant = 1, 2
	if flags&invisible != 0 || def && inBlock && flags&constant == 0 {
		return it, false, nil
	}
	if def && !inBlock {
		te.Value = tag
	} else if mt != nil {
		it.MText = mt
		return it, true, nil
	}
	e, err := project(te, at)
	if err != nil {
		return it, true, err
	}
	if !finiteEntity(e) {
		return it, true, formatErr("non-finite number")
	}
	it.Entity = e
	return it, true, nil
}

// embedded reads the common data of the MTEXT in an attribute of several
// lines, from the entity mode on (§20.4.4 p. 109), and its handles.
func (o *rdObj) embedded() {
	m := o.main
	mode, reactors, noXdic := m.bb(), int(m.bl()), m.bit()
	m.bit() // has data in the data store
	_, book := m.enc()
	m.bd()
	lt, ps, mat := m.bb(), m.bb(), m.bb()
	m.rc() // shadows
	styles := m.bits(3)
	m.bs() // invisible
	m.rc() // lineweight
	if reactors < 0 || reactors > o.hs.left()/8 {
		m.fail(errors.New("bad count of reactors"))
		return
	}
	n := reactors + 1 // the layer
	for _, there := range []bool{mode == entOwned, !noXdic, book, lt == 3, ps == 3, mat == 3, styles&4 != 0, styles&2 != 0, styles&1 != 0} {
		if there {
			n++
		}
	}
	for ; n > 0; n-- {
		o.ref(5)
	}
}

// rawText reads a string without expanding its \U+XXXX escapes, which the
// layout of an MTEXT does.
func (r *bitReader) rawText() string {
	if r.wide {
		return r.wideText()
	}
	return pageText(r.text(), r.page)
}

// mtext reads the fields of an MTEXT (§20.4.46 pp. 148-150). It returns nil for one
// in a tilted plane, and one whose lines go up or down.
func (x *expansion) mtext(o *rdObj, st drawing.Style) (*expand.MText, error) {
	m, f := o.main, x.f
	p, ext, dir := m.bd3r(), m.bd3r(), m.bd3r()
	t := &expand.MText{Style: st, Width: m.bd()}
	if f.ver >= r2007 {
		m.bd() // height of the rectangle
	}
	t.Height = m.bd()
	t.Attach = int(m.bs())
	m.bs() // drawing direction
	t.Drawn = m.bd()
	m.bd()
	t.Value = controlCodes(m.rawText())
	t.Exact = m.bs() == 2
	t.Spacing = m.bd()
	m.bit()
	if f.ver >= R2004 {
		if fl := m.bl(); fl&1 != 0 || f.ver >= r2018 && fl&0x10 != 0 { // the background
			m.bd() // the scale
			m.cmc(f.ver)
			m.bl()
		}
	}
	sh := o.ref(5).h
	if f.ver >= r2018 && m.bit() { // not annotative
		m.bs()
		m.bit()
		o.ref(5)
		m.bl()
		m.bd3r()
		m.bd3r()
		for i := 0; i < 4; i++ {
			m.bd()
		}
		if kind := m.bs(); kind != 0 { // columns
			n := int(m.bl())
			m.bd()
			m.bd()
			auto := m.bit()
			m.bit()
			if n > 1 {
				t.Drawn = 0 // the height of one of them
			}
			for ; !auto && kind == 2 && n > 0 && m.err == nil; n-- {
				m.bd()
			}
		}
	}
	if err := cmp.Or(m.err, o.hs.err); err != nil {
		return nil, formatErr("%v", err)
	}
	name, ok := x.t.styles[sh]
	if !ok {
		return nil, formatErr("text style %X not in the table", sh)
	}
	if !strings.EqualFold(name, "Standard") {
		t.TextStyle = name
	}
	if !finite(p[:]...) || !finite(ext[:]...) || !finite(dir[:]...) || !finite(t.Width, t.Height, t.Drawn, t.Spacing) {
		return nil, formatErr("non-finite number")
	}
	cs, ok := ocs.New(ext)
	if !ok || cs.Tilted() {
		return nil, nil
	}
	d := cs.Vec(1, 0)
	if u, ok := ocs.Unit(dir); ok {
		d = drawing.Point{X: u[0], Y: u[1]}
	}
	if math.Abs(d.Len()-1) > 1e-6 {
		return nil, nil
	}
	t.M = cs.Frame(d, drawing.Point{X: p[0], Y: p[1]})
	return t, nil
}

// dimension reads a DIMENSION of any kind (§20.4.19, §20.4.22-30
// pp. 119, 121-128): the insert of the block that holds its picture, which
// is in world coordinates but for a copy that was moved by its 12-point.
func (x *expansion) dimension(o *rdObj, st drawing.Style, name string) (*expand.Insert, error) {
	m, f := o.main, x.f
	if f.ver >= r2010 {
		m.rc() // version
	}
	ext := m.bd3r()
	m.rd()
	m.rd()
	elev := m.bd()
	m.rc()
	m.skipText()
	for i := 0; i < 6; i++ {
		m.bd() // angles, and scales of the block that nothing uses
	}
	m.bs()
	m.bs()
	m.bd()
	m.bd()
	if f.ver >= r2007 {
		m.bits(3)
	}
	p := drawing.Point{X: m.rd(), Y: m.rd()}
	points := func(n int) {
		for ; n > 0; n-- {
			m.bd3r()
		}
	}
	switch {
	case name == "ARC_DIMENSION":
		points(4)
		m.bit()
		m.bd()
		m.bd()
		m.bit()
		points(2)
	case name == "LARGE_RADIAL_DIMENSION":
		points(2)
		m.bd()
		points(2)
	case o.typ == typeDimOrdinate:
		points(3)
		m.rc()
	case o.typ == typeDimLinear:
		points(3)
		m.bd()
		m.bd()
	case o.typ == typeDimAligned:
		points(3)
		m.bd()
	case o.typ == typeDimAngular3:
		points(4)
	case o.typ == typeDimAngular2:
		m.rd()
		m.rd()
		points(4)
	default: // radius, diameter
		points(2)
		m.bd()
	}
	o.ref(5) // DIMSTYLE
	block := o.ref(5).h
	if err := o.done(); err != nil {
		return nil, err
	}
	if !finite(ext[:]...) || !finite(p.X, p.Y, elev) {
		return nil, formatErr("non-finite number")
	}
	in := &expand.Insert{Style: st, Cols: 1, Rows: 1, Block: x.ask(block)}
	in.M = expand.Translate(drawing.Point{}) // for an extrusion of zero, as cad/dxf
	if cs, ok := ocs.New(ext); ok {
		in.M = expand.Translate(cs.Point(p.X, p.Y, elev))
	}
	return in, nil
}

// face reads the visible edges of a 3DFACE (§20.4.32 pp. 128-129).
func (x *expansion) face(o *rdObj, st drawing.Style) ([]expand.Item, bool, error) {
	m := o.main
	noFlags, flat := m.bit(), m.bit()
	var c [4][3]float64
	c[0][0], c[0][1] = m.rd(), m.rd()
	if !flat {
		c[0][2] = m.rd()
	}
	for i := 1; i < 4; i++ {
		for k := range c[i] {
			c[i][k] = m.dd(c[i-1][k])
		}
	}
	hidden := 0
	if !noFlags {
		hidden = int(m.bs())
	}
	if err := o.done(); err != nil {
		return nil, true, err
	}
	var items []expand.Item
	for i, a := range c {
		if !finite(a[:]...) {
			return nil, true, formatErr("non-finite number")
		}
		b := c[(i+1)%4]
		if hidden&(1<<i) != 0 || a == b {
			continue
		}
		items = append(items, expand.Item{Entity: &drawing.Line{Style: st, P1: drawing.Point{X: a[0], Y: a[1]}, P2: drawing.Point{X: b[0], Y: b[1]}}})
	}
	return items, items != nil, nil // with all edges invisible it does not show
}

// polyline reads a 2D or 3D POLYLINE (§20.4.16-17 pp. 116-118) with its
// vertices, curve-fit ones too. It returns nil for a mesh and one of fewer
// than two points.
func (x *expansion) polyline(o *rdObj, st drawing.Style) (*drawing.Polyline, plane, error) {
	m, f := o.main, x.f
	at := plane{ext: worldZ}
	pl := &drawing.Polyline{Style: st}
	vertex := typeVertex2D
	switch o.typ {
	case typePolyline2D:
		pl.Closed = m.bs()&1 != 0
		m.bs() // curve type
		m.bd() // the widths of new vertices
		m.bd()
		m.bt()
		at.z = m.bd()
		at.ext = m.be()
	case typePolyline3D:
		m.rc()
		pl.Closed = m.rc()&1 != 0
		vertex = typeVertex3D
	default:
		return nil, at, nil
	}
	var list rdBlock
	if f.ver >= R2004 {
		n := int(m.bl())
		list.owned = o.owned(n)
	} else {
		list.first, list.last = o.ref(4).h, o.ref(4).h
	}
	seq := o.ref(3).h
	if err := o.done(); err != nil {
		return nil, at, err
	}
	var widths widthRange
	err := f.walk(list, func(v *rdObj) error {
		if v.typ != vertex || v.mode != entOwned || v.owner != o.handle {
			return formatErr("object %X, type %#x, is no vertex of the POLYLINE", v.handle, v.typ)
		}
		if err := f.take(1); err != nil {
			return err
		}
		m := v.main
		flags, p := m.rc(), m.bd3r()
		w1, w2, bulge := 0.0, 0.0, 0.0
		if vertex == typeVertex2D {
			if w1 = m.bd(); w1 < 0 { // both widths (§20.4.11 p. 114)
				w1 = -w1
				w2 = w1
			} else {
				w2 = m.bd()
			}
			bulge = m.bd()
			if f.ver >= r2010 {
				m.bl() // identifier
			}
			m.bd() // tangent
		}
		if err := v.done(); err != nil {
			return err
		}
		const splineFrame = 16 // a control point: not on the curve
		if flags&splineFrame != 0 {
			return nil
		}
		widths.add(w1)
		widths.add(w2)
		pl.Vertices = append(pl.Vertices, drawing.Vertex{P: drawing.Point{X: p[0], Y: p[1]}, Bulge: bulge})
		return nil
	})
	if err != nil {
		return nil, at, err
	}
	if so, err := f.obj(seq, typeSeqend); err != nil {
		return nil, at, err
	} else if so.owner != o.handle {
		return nil, at, formatErr("SEQEND %X is not that of the POLYLINE", seq)
	}
	if len(pl.Vertices) < 2 {
		return nil, at, nil
	}
	pl.LineWidth = widths.constant()
	return pl, at, nil
}

// hatchEdges reads the edges of a HATCH path (§20.4.75 pp. 188-189) and
// returns them as a loop. It is ErrUnsupported if an edge is not a line or a
// circular arc, or if they do not join.
func (f *rdFile) hatchEdges(m *bitReader) ([]drawing.Vertex, error) {
	n := int(m.bl())
	// An edge takes 142 bits or more, an elliptical arc the least with
	// a spline of no points, 30.
	if n < 0 || n > m.left()/16 {
		return nil, formatErr("HATCH path with %d edges", n)
	}
	if err := f.take(1); err != nil {
		return nil, err
	}
	var paths [][]drawing.Vertex // each with its end as the last vertex
	for ; n > 0 && m.err == nil; n-- {
		if err := f.take(4); err != nil {
			return nil, err
		}
		kind := m.rc()
		p := drawing.Point{X: m.rd(), Y: m.rd()}
		switch {
		case m.err != nil:
		case kind == 1:
			q := drawing.Point{X: m.rd(), Y: m.rd()}
			if !finitePts(p, q) {
				return nil, formatErr("non-finite number")
			}
			paths = append(paths, []drawing.Vertex{{P: p}, {P: q}})
		case kind == 2:
			r, a1, a2, ccw := m.bd(), deg(m.bd()), deg(m.bd()), m.bit()
			if !finitePts(p) || !finite(r, a1, a2) {
				return nil, formatErr("non-finite number")
			}
			paths = append(paths, expand.ArcEdge(p, r, a1, a2, ccw))
		case kind == 3 || kind == 4:
			return nil, unsupported("HATCH path with an elliptical arc or a spline")
		default:
			return nil, formatErr("HATCH path with an edge of type %d", kind)
		}
	}
	if m.err != nil {
		return nil, formatErr("%v", m.err)
	}
	loop := expand.Join(paths)
	if loop == nil {
		return nil, unsupported("HATCH path that does not close")
	}
	return loop, nil
}
