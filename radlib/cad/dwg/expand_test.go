package dwg

import (
	"bytes"
	"errors"
	"fmt"
	"hash/fnv"
	"maps"
	"math"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

var allVersions = append([]Version{R2000, R2004}, newerVersions...)

// blockFile makes a file with blocks and the entities that Write does not
// make, as §20.4 has them, of any version. Model space holds one entity.
type blockFile struct {
	ver         Version
	b           []byte
	line, layer uint64 // the entity of model space, and layer L
	style       uint64
	next        uint64
	objs        map[uint64][]byte
	short       bool // R2000: link by "nolinks", where handles follow each other
}

func newBlockFile(t testing.TB, ver Version) *blockFile {
	x := &blockFile{ver: ver, next: 0x1000, objs: map[uint64][]byte{}}
	x.b, x.line, x.layer = lineFileAs(t, ver)
	f, err := parseFile(x.b, readLimits(nil), false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.toDrawing(); err != nil {
		t.Fatal(err)
	}
	for h := range f.tab.styles {
		x.style = h
	}
	return x
}

func (x *blockFile) alloc() uint64 { x.next++; return x.next }

func (x *blockFile) put(h uint64, o *object) {
	p := o.finish()
	_, k, _ := readMS(p)
	x.objs[h] = p[k : len(p)-2]
}

// file returns the file as it is now.
func (x *blockFile) file(t testing.TB) []byte {
	if x.ver >= R2004 {
		return craft(t, x.b, x.objs, 0, 0)
	}
	b := x.b
	for _, h := range slices.Sorted(maps.Keys(x.objs)) {
		b = relocate(t, b, h, x.objs[h])
	}
	return b
}

// part is an entity: its type, what it has after the common data, and the
// entities it owns.
type part struct {
	typ    int
	common entityCommon // but for the mode, layer and links
	invis  bool
	fields func(o *object, owned []uint64, seqend uint64)
	owned  []part
}

func (x *blockFile) entity(h uint64, c entityCommon, p part) {
	c.color, c.ltypeCode, c.lweight = p.common.color, p.common.ltypeCode, p.common.lweight
	if c.layer = p.common.layer; c.layer == 0 {
		c.layer = x.layer
	}
	owned, seqend := []uint64(nil), uint64(0)
	if p.owned != nil {
		owned = x.list(h, p.owned)
		seqend = x.alloc()
		b := &builder{ver: x.ver}
		x.put(seqend, b.newEntity(typeSeqend, seqend, &entityCommon{owner: h, color: 256, layer: c.layer, lweight: lwCodeByLayer}))
	}
	b := &builder{ver: x.ver}
	o := b.newEntity(p.typ, h, &c)
	if p.invis || x.short && c.mode == entOwned && c.prev|c.next != 0 {
		// Again, with other bits: they are where the two forms of the
		// common data first differ.
		o = x.special(p, h, &c)
	}
	p.fields(o, owned, seqend)
	x.put(h, o)
}

// special is newEntity for an invisible entity, or an R2000 one without its links.
func (x *blockFile) special(p part, h uint64, c *entityCommon) *object {
	b := &builder{ver: x.ver}
	o := b.newObject(p.typ, h, nil)
	m := &o.main
	m.bit(false)
	m.bb(c.mode)
	m.bl(0)
	o.noXdict()
	o.noData()
	nolinks := x.ver < R2004 && x.short
	if x.ver >= R2004 {
		m.enc(c.color, nil)
	} else {
		m.bit(nolinks)
		m.cmc(c.color)
	}
	m.bd(1)
	m.bb(c.ltypeCode)
	m.bb(0)
	if m.ver >= r2007 {
		m.bb(0)
		m.rc(0)
	}
	if m.ver >= r2010 {
		m.bits(0, 3)
	}
	if p.invis {
		m.bs(1)
	} else {
		m.bs(0)
	}
	m.rc(c.lweight)
	if c.mode == entOwned {
		o.hs.handle(softPointer, c.owner)
	}
	o.nullXdict()
	if x.ver < R2004 && !nolinks {
		o.hs.handle(softPointer, c.prev)
		o.hs.handle(softPointer, c.next)
	}
	o.hs.handle(hardPointer, c.layer)
	return o
}

// list writes the entities ps of owner and returns their handles.
func (x *blockFile) list(owner uint64, ps []part) []uint64 {
	hs := make([]uint64, len(ps))
	for i := range hs {
		hs[i] = x.alloc()
	}
	for i, p := range ps {
		c := entityCommon{owner: owner}
		if i > 0 {
			c.prev = hs[i-1]
		}
		if i < len(hs)-1 {
			c.next = hs[i+1]
		}
		x.entity(hs[i], c, p)
	}
	return hs
}

// model makes p the entity of model space.
func (x *blockFile) model(p part) { x.entity(x.line, entityCommon{mode: entMspace}, p) }

// block adds a block and returns the handle of its record.
func (x *blockFile) block(name string, base [3]float64, ps ...part) uint64 {
	h := x.alloc()
	x.blockAt(h, name, base, false, x.list(h, ps))
	return h
}

func (x *blockFile) blockAt(h uint64, name string, base [3]float64, xref bool, hs []uint64) {
	b := &builder{ver: x.ver}
	o := b.newPlainObject(typeBlockHeader, h, nil)
	m := &o.main
	tableEntry(m, []byte(name))
	m.bits(0, 2)
	m.bit(xref)
	m.bits(0, 2)
	if x.ver >= R2004 && !xref {
		m.bl(int32(len(hs)))
	}
	m.bd3(base[0], base[1], base[2])
	m.text(nil)
	m.rc(1) // one insert
	m.rc(0)
	m.text(nil)
	m.bl(3) // preview
	m.rawBytes([]byte{1, 2, 3})
	if x.ver >= r2007 {
		m.bs(0)
		m.bit(true)
		m.rc(0)
	}
	blk, endblk := x.alloc(), x.alloc()
	o.ownerAndXdict(0)
	o.hs.handle(hardPointer, 0)
	o.hs.handle(hardOwner, blk)
	if !xref {
		b.owned(o, hs)
	}
	o.hs.handle(hardOwner, endblk)
	o.hs.handle(softPointer, x.line)
	o.hs.handle(hardPointer, 0)
	x.put(h, o)
}

// byLayer is the common data of most entities here.
var byLayer = entityCommon{color: 256, lweight: lwCodeByLayer}

func simple(typ int, fields func(m *bitWriter)) part {
	return part{typ: typ, common: byLayer, fields: func(o *object, _ []uint64, _ uint64) { fields(&o.main) }}
}

func linePart(x1, y1, x2, y2 float64) part {
	return simple(typeLine, func(m *bitWriter) {
		m.bit(true)
		m.rd(x1)
		m.dd(x2, x1)
		m.rd(y1)
		m.dd(y2, y1)
		m.bt(0)
		m.beDefault()
	})
}

// insertion is an INSERT, or a MINSERT if it has columns.
type insertion struct {
	block      uint64
	at         [3]float64
	scale      [3]float64 // zero for 1
	rot        float64    // radians
	ext        [3]float64 // zero for upright
	cols, rows int16
	col, row   float64
	attribs    []part
}

func (in insertion) part() part {
	typ := typeInsert
	if in.cols != 0 {
		typ = typeMinsert
	}
	return part{typ: typ, common: byLayer, owned: in.attribs, fields: func(o *object, owned []uint64, seqend uint64) {
		m := &o.main
		m.bd3(in.at[0], in.at[1], in.at[2])
		switch s := in.scale; {
		case s == [3]float64{}, s == [3]float64{1, 1, 1}:
			m.bb(3)
		case s[0] == 1:
			m.bb(1)
			m.dd(s[1], 1)
			m.dd(s[2], 1)
		case s[0] == s[1] && s[0] == s[2]:
			m.bb(2)
			m.rd(s[0])
		default:
			m.bb(0)
			m.rd(s[0])
			m.dd(s[1], s[0])
			m.dd(s[2], s[0])
		}
		m.bd(in.rot)
		if in.ext == [3]float64{} {
			in.ext = worldZ
		}
		m.bd3(in.ext[0], in.ext[1], in.ext[2])
		m.bit(owned != nil)
		if owned != nil && m.ver >= R2004 {
			m.bl(int32(len(owned)))
		}
		if in.cols != 0 {
			m.bs(in.cols)
			m.bs(in.rows)
			m.bd(in.col)
			m.bd(in.row)
		}
		o.hs.handle(hardPointer, in.block)
		if owned != nil {
			(&builder{ver: m.ver}).owned(o, owned)
			o.hs.handle(hardOwner, seqend)
		}
	}}
}

// textFields writes what TEXT, ATTRIB and ATTDEF start with.
func textFields(o *object, style uint64, x, y float64, s string) {
	m := &o.main
	m.rc(0xFF)
	m.rd2(x, y)
	m.beDefault()
	m.bt(0)
	m.rd(2) // height
	m.text([]byte(s))
	o.hs.handle(hardPointer, style)
}

// attribute is an ATTRIB or ATTDEF; lines makes it one of several lines, for
// R2018.
func (x *blockFile) attribute(typ int, px, py float64, tag, value, lines string, flags byte) part {
	return part{typ: typ, common: byLayer, fields: func(o *object, _ []uint64, _ uint64) {
		m := &o.main
		textFields(o, x.style, px, py, value)
		if m.ver >= r2010 {
			m.rc(0)
		}
		if m.ver >= r2018 {
			if lines == "" {
				m.rc(1)
			} else {
				m.rc(2)
				m.bb(entMspace)
				m.bl(1)
				m.bit(true)
				m.bit(false)
				m.enc(256, nil)
				m.bd(1)
				m.bb(0)
				m.bb(0)
				m.bb(0)
				m.rc(0)
				m.bits(0, 3)
				m.bs(0)
				m.rc(lwCodeByLayer)
				o.hs.handle(softPointer, x.line)
				o.hs.handle(hardPointer, x.layer)
				mtextFields(o, x.style, px, py, lines)
				m.bs(2)
				m.rawBytes([]byte{1, 2})
				o.hs.handle(hardPointer, 0)
				m.bs(0)
			}
		}
		m.text([]byte(tag))
		m.bs(0)
		m.rc(flags)
		if m.ver >= r2007 {
			m.bit(false)
		}
		if typ == typeAttdef {
			if m.ver >= r2010 {
				m.rc(0)
			}
			m.text([]byte("prompt"))
		}
	}}
}

func mtextFields(o *object, style uint64, x, y float64, s string) {
	m := &o.main
	m.bd3(x, y, 0)
	m.bd3(0, 0, 1)
	m.bd3(1, 0, 0)
	m.bd(0)
	if m.ver >= r2007 {
		m.bd(0)
	}
	m.bd(3) // height
	m.bs(1) // top left
	m.bs(1)
	m.bd(8)
	m.bd(5)
	m.text([]byte(s))
	m.bs(1)
	m.bd(1)
	m.bit(false)
	if m.ver >= R2004 {
		m.bl(1) // a background
		m.bd(1.5)
		m.cmc(3)
		m.bl(0)
	}
	o.hs.handle(hardPointer, style)
	if m.ver >= r2018 {
		m.bit(true)
		m.bs(0)
		m.bit(true)
		o.hs.handle(hardPointer, 0)
		m.bl(1)
		m.bd3(1, 0, 0)
		m.bd3(x, y, 0)
		for range 4 {
			m.bd(0)
		}
		m.bs(2) // columns, one of them
		m.bl(1)
		m.bd(0)
		m.bd(0)
		m.bit(false)
		m.bit(false)
		m.bd(7)
	}
}

func (x *blockFile) mtext(px, py float64, s string) part {
	return part{typ: typeMText, common: byLayer, fields: func(o *object, _ []uint64, _ uint64) { mtextFields(o, x.style, px, py, s) }}
}

// vertices2D is an old polyline of the points; those with flag 16 are
// control points.
func vertices2D(flags int16, width float64, vs ...[4]float64) part {
	var ps []part
	for _, v := range vs { // x, y, bulge, flags
		ps = append(ps, simple(typeVertex2D, func(m *bitWriter) {
			m.rc(byte(v[3]))
			m.bd3(v[0], v[1], 0)
			m.bd(-width)
			if width == 0 {
				m.bd(0)
			}
			m.bd(v[2])
			if m.ver >= r2010 {
				m.bl(7)
			}
			m.bd(0)
		}))
	}
	return part{typ: typePolyline2D, common: byLayer, owned: ps, fields: func(o *object, owned []uint64, seqend uint64) {
		m := &o.main
		m.bs(flags)
		m.bs(5) // curve type
		m.bd(width)
		m.bd(width)
		m.bt(0)
		m.bd(0)
		m.beDefault()
		if m.ver >= R2004 {
			m.bl(int32(len(owned)))
		}
		(&builder{ver: m.ver}).owned(o, owned)
		o.hs.handle(hardOwner, seqend)
	}}
}

func vertices3D(closed bool, vs ...[3]float64) part {
	var ps []part
	for _, v := range vs {
		ps = append(ps, simple(typeVertex3D, func(m *bitWriter) {
			m.rc(32)
			m.bd3(v[0], v[1], v[2])
		}))
	}
	return part{typ: typePolyline3D, common: byLayer, owned: ps, fields: func(o *object, owned []uint64, seqend uint64) {
		m := &o.main
		m.rc(0)
		if closed {
			m.rc(1)
		} else {
			m.rc(0)
		}
		if m.ver >= R2004 {
			m.bl(int32(len(owned)))
		}
		(&builder{ver: m.ver}).owned(o, owned)
		o.hs.handle(hardOwner, seqend)
	}}
}

// dimension is one of a type 0x14 to 0x1A that shows block, moved by x, y.
func dimension(typ int, block uint64, x, y float64) part {
	return part{typ: typ, common: byLayer, fields: func(o *object, _ []uint64, _ uint64) {
		m := &o.main
		if m.ver >= r2010 {
			m.rc(0)
		}
		m.bd3(0, 0, 1)
		m.rd2(9, 9)
		m.bd(0)
		m.rc(0)
		m.text([]byte("<>"))
		for range 6 {
			m.bd(0)
		}
		m.bs(5)
		m.bs(1)
		m.bd(1)
		m.bd(42)
		if m.ver >= r2007 {
			m.bits(0, 3)
		}
		m.rd2(x, y)
		points := map[int]int{typeDimOrdinate: 3, typeDimLinear: 3, typeDimAligned: 3, typeDimAngular3: 4, typeDimAngular2: 4, typeDimRadius: 2, typeDimDiameter: 2}[typ]
		if typ == typeDimAngular2 {
			m.rd2(8, 8)
		}
		for range points {
			m.bd3(7, 7, 7)
		}
		switch typ {
		case typeDimOrdinate:
			m.rc(1)
		case typeDimLinear:
			m.bd(3)
			m.bd(3)
		case typeDimAligned, typeDimRadius, typeDimDiameter:
			m.bd(3)
		}
		o.hs.handle(hardPointer, 0)
		o.hs.handle(hardPointer, block)
	}}
}

func leader(ps ...[3]float64) part {
	return part{typ: typeLeader, common: byLayer, fields: func(o *object, _ []uint64, _ uint64) {
		m := &o.main
		m.bit(false)
		m.bs(3)
		m.bs(0)
		m.bl(int32(len(ps)))
		for _, p := range ps {
			m.bd3(p[0], p[1], p[2])
		}
		m.bd3(0, 0, 0)
		m.bd3(0, 0, 1)
		m.bd3(1, 0, 0)
		m.bd3(0, 0, 0)
		m.bd3(0, 0, 0)
		if m.ver < r2010 {
			m.bd(1)
			m.bd(2)
		}
		m.bit(false)
		m.bit(true)
		m.bs(0)
		m.bit(false)
		m.bit(false)
		o.hs.handle(hardPointer, 0)
		o.hs.handle(hardPointer, 0)
	}}
}

func solid(typ int, ps [4][2]float64) part {
	return simple(typ, func(m *bitWriter) {
		m.bt(0)
		m.bd(0)
		for _, p := range ps {
			m.rd2(p[0], p[1])
		}
		m.beDefault()
	})
}

// edgeHatch is a solid HATCH with a path whose edges edges writes.
func edgeHatch(isSolid bool, n int32, edges func(m *bitWriter)) part {
	return simple(typeHatch, func(m *bitWriter) {
		if m.ver >= R2004 {
			m.bl(0)
			m.bl(0)
			m.bd(0)
			m.bd(0)
			m.bl(0)
			m.bd(0)
			m.bl(0)
			m.text(nil)
		}
		m.bd3(0, 0, 0) // height, and the start of the extrusion
		m.bd(1)
		m.text([]byte("SOLID"))
		m.bit(isSolid)
		m.bit(false)
		m.bl(1)
		m.bl(1) // an outer path, of edges
		m.bl(n)
		edges(m)
		m.bl(0)
		m.bs(0)
		m.bs(1)
		if !isSolid {
			m.bd2(0, 1)
			m.bit(false)
			m.bs(0)
		}
		m.bl(0)
	})
}

// show gives the entities as short lines.
func show(d *drawing.Drawing) []string {
	num := func(f float64) string {
		s := strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.3f", f), "0"), ".")
		if s == "-0" {
			return "0"
		}
		return s
	}
	pt := func(p drawing.Point) string { return num(p.X) + "," + num(p.Y) }
	vs := func(vs []drawing.Vertex) (s string) {
		for _, v := range vs {
			s += " " + pt(v.P)
			if v.Bulge != 0 {
				s += "~" + num(v.Bulge)
			}
		}
		return s
	}
	var out []string
	for _, e := range d.Entities {
		var s string
		switch e := e.(type) {
		case *drawing.Line:
			s = "line " + pt(e.P1) + " " + pt(e.P2)
		case *drawing.Polyline:
			s = fmt.Sprintf("polyline%s %v %s", vs(e.Vertices), e.Closed, num(e.LineWidth))
		case *drawing.Hatch:
			s = "hatch"
			for _, l := range e.Loops {
				s += vs(l)
			}
		case *drawing.Text:
			s = fmt.Sprintf("text %s %s %s %q", pt(e.Insert), num(e.Height), num(e.Rotation), e.Value)
		default:
			s = fmt.Sprintf("%T", e)
		}
		if a := e.EntityStyle().ACI; a != 256 {
			s += fmt.Sprint(" aci ", a)
		}
		out = append(out, s)
	}
	return out
}

func expanding(b []byte, o ReadOptions) (*drawing.Drawing, map[string]int, error) {
	var left map[string]int
	o.Expand, o.Skipped = true, &left
	d, err := Read(bytes.NewReader(b), &o)
	return d, left, err
}

// Everything that Expand reads, in a block that is moved, turned and scaled.
func TestExpand(t *testing.T) {
	t.Parallel()
	for _, short := range []bool{false, true} {
		for _, ver := range allVersions {
			if short && ver != R2000 {
				continue
			}
			x := newBlockFile(t, ver)
			x.short = short
			file := x.everything()
			d, left, err := expanding(file.file(t), ReadOptions{})
			if err != nil {
				t.Errorf("%s: %v", ver, err)
				continue
			}
			want := []string{ // the block's x goes up, its y left; from (1, 0) to (10, 20), twice the size
				"line 10,20 10,22 aci 5",
				"line 6,20 6,20",
				"hatch 10,20 10,22 8,22 8,20",
				"hatch 10,20 10,22 8,22",
				"line 10,20 10,22",
				"line 8,22 8,20",
				"line 8,20 10,20",
				"polyline 10,20 10,24 8,24 false 0",
				"polyline 10,20 10,26 4,26~1 true 1",
				"polyline 10,20 10,26 8,26 true 0",
				`text 14,24 6 90 "ab"`,
				`text 24,24 6 90 "cd"`,
				`text -10,20 4 90 "constant"`,
				"line 100,20 100,40", // the dimension's block, moved by 5,-45
				"hatch 10,20 10,24~1",
				`text 50,60 2 0 "shown"`,
			}
			lines := []string{`text 70,67 3 0 "one"`, `text 70,62 3 0 "two"`}
			if ver < r2018 {
				lines = []string{`text 70,70 2 0 "first"`}
			}
			want = append(want, lines...)
			if got := show(d); !slices.Equal(got, want) {
				t.Errorf("%s:\n%s\nwant\n%s", ver, strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
			if w := map[string]int{"XLINE": 1, "HATCH": 1}; !maps.Equal(left, w) {
				t.Errorf("%s: without %v, not %v", ver, left, w)
			}
			// Without Expand all is as before.
			if _, err := Read(bytes.NewReader(file.file(t)), nil); !errors.Is(err, ErrUnsupported) {
				t.Errorf("%s: %v by default", ver, err)
			}
			if d, left, err := skipping(file.file(t)); err != nil || len(d.Entities) != 0 || left["INSERT"] != 1 {
				t.Errorf("%s: with SkipUnsupported %v, %v", ver, left, err)
			}
		}
	}
}

// everything makes x a file with all that Expand reads.
func (x *blockFile) everything() *blockFile {
	dim := x.block("*D", [3]float64{}, linePart(-5, 0, 5, 0))
	byBlock := linePart(1, 0, 2, 0)
	byBlock.common.color = 0
	hidden := linePart(0, 0, 9, 9)
	hidden.invis = true
	x.model(x.insertAll(dim, byBlock, hidden))
	return x
}

func (x *blockFile) insertAll(dim uint64, byBlock, hidden part) part {
	quad := [4][2]float64{{1, 0}, {2, 0}, {1, 1}, {2, 1}}
	face := simple(type3DFace, func(m *bitWriter) {
		m.bit(false)
		m.bit(false)
		m.rd2(1, 0)
		m.rd(5)
		c := [4][3]float64{{1, 0, 5}, {2, 0, 5}, {2, 1, 5}, {1, 1, 5}}
		for i := 1; i < 4; i++ {
			for k := range 3 {
				m.dd(c[i][k], c[i-1][k])
			}
		}
		m.bs(2) // the second edge does not show
	})
	block := x.block("B", [3]float64{1, 0, 0},
		byBlock,
		hidden,
		simple(typePoint, func(m *bitWriter) { m.bd3(1, 2, 3); m.bt(0); m.beDefault(); m.bd(0) }),
		solid(typeSolid, quad),
		solid(typeTrace, [4][2]float64{{1, 0}, {2, 0}, {2, 1}, {2, 1}}),
		face,
		leader([3]float64{1, 0, 0}, [3]float64{3, 0, 0}, [3]float64{3, 1, 9}),
		vertices2D(1|4, 0.5, [4]float64{1, 0}, [4]float64{50, 50, 0, 16}, [4]float64{4, 0, 0, 8}, [4]float64{4, 3, 1}),
		vertices3D(true, [3]float64{1, 0, 7}, [3]float64{4, 0, 8}, [3]float64{4, 1, 9}),
		x.mtext(3, 1, `ab\Pcd`),
		x.attribute(typeAttdef, 1, 1, "TAG", "not shown", "", 0),
		x.attribute(typeAttdef, 1, 10, "TAG", "constant", "", 2),
		dimension(typeDimLinear, dim, 6, -45),
		edgeHatch(true, 2, func(m *bitWriter) {
			m.rc(1)
			m.rd2(1, 0)
			m.rd2(3, 0)
			m.rc(2) // from 3,0 over the top to 1,0
			m.rd2(2, 0)
			m.bd(1)
			m.bd(0)
			m.bd(math.Pi)
			m.bit(true)
		}),
		edgeHatch(false, 0, func(m *bitWriter) {}),
		simple(0x29, func(m *bitWriter) { m.bd3(0, 0, 0); m.bd3(1, 0, 0) }), // XLINE
	)
	in := insertion{block: block, at: [3]float64{10, 20, 0}, scale: [3]float64{2, 2, 2}, rot: math.Pi / 2, attribs: []part{
		x.attribute(typeAttrib, 50, 60, "TAG", "shown", "", 0),
		x.attribute(typeAttrib, 50, 60, "TAG", "invisible", "", 1),
		x.attribute(typeAttrib, 70, 70, "TAG", "first", `one\Ptwo`, 0),
	}}.part()
	in.common.color = 5
	return in
}

// Each entity on its own in model space, or in a block with one INSERT.
func TestExpandOne(t *testing.T) {
	t.Parallel()
	inf, nan := math.Inf(1), math.NaN()
	arc := func(a1, a2 float64, ccw bool) func(m *bitWriter) { // on the line from 1,0 to -1,0
		return func(m *bitWriter) {
			m.rc(1)
			m.rd2(-1, 0)
			m.rd2(1, 0)
			m.rc(2)
			m.rd2(0, 0)
			m.bd(1)
			m.bd(a1)
			m.bd(a2)
			m.bit(ccw)
		}
	}
	square := func(x *blockFile) uint64 {
		return x.block("S", [3]float64{}, linePart(1, 0, 2, 0))
	}
	left := func(kind string) map[string]int { return map[string]int{kind: 1} }
	for name, c := range map[string]struct {
		make func(x *blockFile) part
		want []string
		left map[string]int
		err  error
	}{
		"MINSERT": {make: func(x *blockFile) part {
			return insertion{block: square(x), at: [3]float64{10, 0, 0}, scale: [3]float64{2, 3, 1}, rot: math.Pi / 2, cols: 2, rows: 2, col: 5, row: 7}.part()
		}, want: []string{"line 10,2 10,4", "line 10,7 10,9", "line 3,2 3,4", "line 3,7 3,9"}},
		"MINSERT of none": {make: func(x *blockFile) part {
			return insertion{block: square(x), cols: -3, rows: 0x7FFF - 0x7FFF, col: 5}.part()
		}, want: []string{"line 1,0 2,0"}},
		"mirrored": {make: func(x *blockFile) part {
			return insertion{block: square(x), at: [3]float64{10, 1, 0}, ext: [3]float64{0, 0, -1}}.part()
		}, want: []string{"line -11,1 -12,1"}},
		"tilted": {make: func(x *blockFile) part {
			return insertion{block: square(x), ext: [3]float64{1, 0, 0}, attribs: []part{x.attribute(typeAttrib, 1, 2, "T", "kept", "", 0)}}.part()
		}, want: []string{`text 1,2 2 0 "kept"`}, left: left("INSERT")},
		"no extrusion": {make: func(x *blockFile) part {
			p := insertion{block: square(x), ext: [3]float64{0, 0, 1e-320}}.part()
			return p
		}, want: []string{"line 1,0 2,0"}},
		"scale of zero": {make: func(x *blockFile) part {
			return insertion{block: square(x), scale: [3]float64{0, 2, 2}}.part()
		}, left: left("INSERT")},
		"too large": {make: func(x *blockFile) part {
			return insertion{block: square(x), at: [3]float64{1e308, 0, 0}, scale: [3]float64{1.7e308, 1, 1}}.part()
		}, left: left("LINE")},
		"no block":        {make: func(x *blockFile) part { return insertion{}.part() }, left: left("INSERT")},
		"no block at all": {make: func(x *blockFile) part { return insertion{block: 0xABCDEF}.part() }, err: ErrFormat},
		"not a block":     {make: func(x *blockFile) part { return insertion{block: x.layer}.part() }, err: ErrFormat},
		"model space": {make: func(x *blockFile) part {
			h := x.alloc()
			x.blockAt(h, "*Model_Space", [3]float64{}, false, x.list(h, []part{linePart(0, 0, 1, 1)}))
			return insertion{block: h}.part()
		}, left: left("INSERT")},
		"a sheet": {make: func(x *blockFile) part {
			h := x.alloc()
			x.blockAt(h, "*PAPER_SPACE12", [3]float64{}, false, x.list(h, []part{linePart(0, 0, 1, 1)}))
			return insertion{block: h}.part()
		}, left: left("INSERT")},
		"another file": {make: func(x *blockFile) part {
			h := x.alloc()
			x.blockAt(h, "X", [3]float64{}, true, nil)
			return insertion{block: h}.part()
		}, left: left("INSERT")},
		"an empty block": {make: func(x *blockFile) part { return insertion{block: x.block("E", [3]float64{})}.part() }},
		"base point": {make: func(x *blockFile) part {
			return insertion{block: x.block("S", [3]float64{nan, 0, 0}, linePart(1, 0, 2, 0))}.part()
		}, err: ErrFormat},
		"an entity of another block": {make: func(x *blockFile) part {
			h := x.alloc()
			x.blockAt(h, "X", [3]float64{}, false, x.list(square(x), []part{linePart(0, 0, 1, 1)}))
			return insertion{block: h}.part()
		}, err: ErrFormat},
		"NaN": {make: func(x *blockFile) part {
			return insertion{block: square(x), at: [3]float64{nan, 0, 0}}.part()
		}, err: ErrFormat},
		"an infinite scale": {make: func(x *blockFile) part {
			return insertion{block: square(x), scale: [3]float64{1, 1, inf}}.part()
		}, err: ErrFormat},
		"an infinite turn": {make: func(x *blockFile) part {
			return insertion{block: square(x), rot: inf}.part()
		}, err: ErrFormat},
		"an infinite step": {make: func(x *blockFile) part {
			return insertion{block: square(x), cols: 2, col: -inf}.part()
		}, err: ErrFormat},
		"no attribute": {make: func(x *blockFile) part {
			return insertion{block: square(x), attribs: []part{linePart(0, 0, 1, 1)}}.part()
		}, err: ErrFormat},
		"NaN in a block": {make: func(x *blockFile) part {
			return insertion{block: x.block("S", [3]float64{}, linePart(nan, 0, 2, 0))}.part()
		}, err: ErrFormat},
		"ATTDEF": {make: func(x *blockFile) part { return x.attribute(typeAttdef, 1, 2, "TAG", "value", "", 0) },
			want: []string{`text 1,2 2 0 "TAG"`}},
		"POINT with NaN": {make: func(x *blockFile) part {
			return simple(typePoint, func(m *bitWriter) { m.bd3(nan, 2, 3); m.bt(0); m.beDefault(); m.bd(0) })
		}, err: ErrFormat},
		"LEADER of one point": {make: func(x *blockFile) part { return leader([3]float64{1, 2, 3}) }, left: left("LEADER")},
		"POLYLINE of one point": {make: func(x *blockFile) part { return vertices2D(0, 0, [4]float64{1, 2}) },
			left: left("POLYLINE")},
		"POLYLINE, 3D points": {make: func(x *blockFile) part {
			p := vertices2D(0, 0, [4]float64{1, 2}, [4]float64{3, 4})
			p.owned = vertices3D(false, [3]float64{1, 2, 3}, [3]float64{1, 2, 4}).owned
			return p
		}, err: ErrFormat},
		"mesh": {make: func(x *blockFile) part {
			return simple(typePolylineMesh, func(m *bitWriter) {})
		}, left: left("POLYLINE")},
		"SOLID with infinity": {make: func(x *blockFile) part {
			return solid(typeSolid, [4][2]float64{{1, 0}, {2, 0}, {1, inf}, {2, 1}})
		}, err: ErrFormat},
		"3DFACE, all hidden": {make: func(x *blockFile) part {
			return simple(type3DFace, func(m *bitWriter) {
				m.bit(false)
				m.bit(true)
				m.rd2(0, 0)
				for range 9 {
					m.dd(1, 0)
				}
				m.bs(15)
			})
		}},
		"DIMENSION without a block": {make: func(x *blockFile) part { return dimension(typeDimRadius, 0, 0, 0) },
			left: left("DIMENSION")},
		"DIMENSION with NaN": {make: func(x *blockFile) part { return dimension(typeDimRadius, 0, nan, 0) },
			err: ErrFormat},
		"LWPOLYLINE of no points": {make: func(x *blockFile) part {
			return simple(typeLwpolyline, func(m *bitWriter) { m.bs(0); m.bl(0) })
		}, left: left("LWPOLYLINE")},
		"LWPOLYLINE of one point": {make: func(x *blockFile) part {
			return simple(typeLwpolyline, func(m *bitWriter) { m.bs(0); m.bl(1); m.rd2(1, 2) })
		}, left: left("LWPOLYLINE")},
		"HATCH, arc":             {make: func(x *blockFile) part { return edgeHatch(true, 2, arc(0, math.Pi, true)) }, want: []string{"hatch -1,0 1,0~1"}},
		"HATCH, clockwise":       {make: func(x *blockFile) part { return edgeHatch(true, 2, arc(0, math.Pi, false)) }, want: []string{"hatch -1,0 1,0~-1"}},
		"HATCH, arc of infinity": {make: func(x *blockFile) part { return edgeHatch(true, 2, arc(0, inf, false)) }, err: ErrFormat},
		"HATCH, a gap":           {make: func(x *blockFile) part { return edgeHatch(true, 2, arc(0, 2, true)) }, left: left("HATCH")},
		"HATCH, spline":          {make: func(x *blockFile) part { return edgeHatch(true, 1, func(m *bitWriter) { m.rc(4); m.rd2(0, 0) }) }, left: left("HATCH")},
		"HATCH, no such edge":    {make: func(x *blockFile) part { return edgeHatch(true, 1, func(m *bitWriter) { m.rc(9); m.rd2(0, 0) }) }, err: ErrFormat},
		"HATCH, many edges":      {make: func(x *blockFile) part { return edgeHatch(true, math.MaxInt32, arc(0, 1, true)) }, err: ErrFormat},
		"HATCH, minus one edge":  {make: func(x *blockFile) part { return edgeHatch(true, -1, arc(0, 1, true)) }, err: ErrFormat},
		"HATCH, cut off":         {make: func(x *blockFile) part { return edgeHatch(true, 9, arc(0, 1, true)) }, err: ErrFormat},
	} {
		for _, ver := range allVersions {
			if !sampled(6, name, string(ver)) {
				continue
			}
			x := newBlockFile(t, ver)
			x.model(c.make(x))
			d, out, err := expanding(x.file(t), ReadOptions{})
			if c.err != nil {
				if !errors.Is(err, c.err) {
					t.Errorf("%s, %s: %v, want %v", ver, name, err, c.err)
				}
				continue
			}
			if err != nil {
				t.Errorf("%s, %s: %v", ver, name, err)
				continue
			}
			if got := show(d); !slices.Equal(got, c.want) || !maps.Equal(out, c.left) {
				t.Errorf("%s, %s: %q without %v, want %q without %v", ver, name, got, out, c.want, c.left)
			}
			// SkipUnsupported adds nothing to Expand.
			d2, out2, err := expanding(x.file(t), ReadOptions{SkipUnsupported: true})
			if err != nil || !slices.Equal(show(d2), show(d)) || !maps.Equal(out, out2) {
				t.Errorf("%s, %s: %v with SkipUnsupported", ver, name, err)
			}
		}
	}
}

// Blocks that hold themselves, deep ones, and few bytes for many copies end
// soon, with what can be kept or ErrTooLarge.
func TestExpandHostile(t *testing.T) {
	for _, ver := range allVersions {
		if testing.Short() && ver != r2018 {
			continue
		}
		read := func(name string, opt ReadOptions, want error, entities int, left map[string]int, make func(x *blockFile) part) {
			t.Helper()
			if testing.Short() && opt.MaxEntities == 0 {
				opt.MaxEntities = 1 << 14
			}
			x := newBlockFile(t, ver)
			x.model(make(x))
			d, out, err := expanding(x.file(t), opt)
			switch {
			case !errors.Is(err, want), want == nil && err != nil:
				t.Errorf("%s, %s: %v, want %v", ver, name, err, want)
			case err == nil && (len(d.Entities) != entities || !maps.Equal(out, left)):
				t.Errorf("%s, %s: %d entities without %v, want %d without %v", ver, name, len(d.Entities), out, entities, left)
			}
		}
		// loop makes n blocks, of which each holds a line and the next, and the
		// last the first.
		loop := func(n int) func(x *blockFile) part {
			return func(x *blockFile) part {
				hs := make([]uint64, n)
				for i := range hs {
					hs[i] = x.alloc()
				}
				for i, h := range hs {
					in := insertion{block: hs[(i+1)%n], at: [3]float64{1, 0, 0}}.part()
					x.blockAt(h, "B", [3]float64{}, false, x.list(h, []part{linePart(0, 0, 1, 0), in}))
				}
				return insertion{block: hs[0]}.part()
			}
		}
		one := map[string]int{"INSERT": 1}
		read("a block in itself", ReadOptions{}, nil, 1, one, loop(1))
		read("three blocks round", ReadOptions{}, nil, 3, one, loop(3))
		read("200 deep", ReadOptions{}, nil, 128, one, loop(200))
		array := func(what ...part) func(x *blockFile) part {
			return func(x *blockFile) part {
				return insertion{block: x.block("B", [3]float64{}, what...), cols: math.MaxInt16, rows: math.MaxInt16, col: 1, row: 1}.part()
			}
		}
		read("32767 x 32767", ReadOptions{}, ErrTooLarge, 0, nil, array(linePart(0, 0, 1, 1)))
		read("32767 x 32767 of what is left out", ReadOptions{}, ErrTooLarge, 0, nil, array(simple(0x29, func(m *bitWriter) {})))
		read("32767 x 32767 of nothing", ReadOptions{}, nil, 0, nil, array())
		read("32767 x 32767 vertices", ReadOptions{MaxEntities: -1, MaxVertices: 1 << 16}, ErrTooLarge, 0, nil, array(leader([3]float64{}, [3]float64{1}, [3]float64{2})))
		read("doubling", ReadOptions{}, ErrTooLarge, 0, nil, func(x *blockFile) part {
			h := x.block("B", [3]float64{}, linePart(0, 0, 1, 1))
			for range 40 {
				h = x.block("B", [3]float64{}, insertion{block: h}.part(), insertion{block: h}.part())
			}
			return insertion{block: h}.part()
		})
		read("MaxEntities", ReadOptions{MaxEntities: 3}, ErrTooLarge, 0, nil, func(x *blockFile) part {
			return insertion{block: x.block("B", [3]float64{}, linePart(0, 0, 1, 1)), cols: 4}.part()
		})
		read("MaxEntities, just enough", ReadOptions{MaxEntities: 4}, nil, 4, nil, func(x *blockFile) part {
			return insertion{block: x.block("B", [3]float64{}, linePart(0, 0, 1, 1)), cols: 4}.part()
		})
		// Copies may have more vertices than the cap that grows with the file.
		read("many vertices from few", ReadOptions{MaxEntities: 30000}, nil, 30000, nil, func(x *blockFile) part {
			return insertion{block: x.block("B", [3]float64{}, leader([3]float64{}, [3]float64{1}, [3]float64{2})), cols: 30000, col: 1}.part()
		})
	}
}

// The lists that R2000 links and later versions count, with wrong handles.
func TestExpandLists(t *testing.T) {
	t.Parallel()
	for _, ver := range allVersions {
		x := newBlockFile(t, ver)
		h := x.alloc()
		hs := x.list(h, []part{linePart(0, 0, 1, 0), linePart(1, 0, 2, 0)})
		x.entity(hs[1], entityCommon{owner: h, prev: hs[0], next: hs[0]}, linePart(1, 0, 2, 0)) // back to the first
		for name, c := range map[string]struct {
			list []uint64
			want error
		}{
			"as it is":     {hs, nil},
			"no such one":  {[]uint64{hs[0], 0x7FFFFF}, ErrFormat},
			"a loop":       {[]uint64{hs[0], hs[1], hs[0], h}, ErrFormat},
			"starts wrong": {[]uint64{h, hs[1]}, ErrFormat},
		} {
			x.blockAt(h, "B", [3]float64{}, false, c.list)
			x.model(insertion{block: h}.part())
			d, _, err := expanding(x.file(t), ReadOptions{})
			if !errors.Is(err, c.want) || c.want == nil && (err != nil || len(d.Entities) != 2) {
				t.Errorf("%s, %s: %v, want %v", ver, name, err, c.want)
			}
		}
	}
}

// sampled says if a test runs the case with these names: with -short one in n
// of them, always the same ones.
func sampled(n uint32, names ...string) bool {
	h := fnv.New32a()
	for _, s := range names {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	return !testing.Short() || h.Sum32()>>7%n == 0
}

// FuzzReadExpand changes bytes of the objects of a file with all that Expand
// reads, whose checksums stay right. at picks the object and the byte.
func FuzzReadExpand(f *testing.F) {
	type base struct {
		b  []byte
		hs []uint64
	}
	files := make([]base, len(allVersions))
	lim := &ReadOptions{Expand: true, MaxEntities: 2000, MaxVertices: 20000}
	for i, v := range allVersions {
		x := newBlockFile(f, v).everything()
		files[i] = base{x.file(f), append(slices.Sorted(maps.Keys(x.objs)), x.style, x.layer)}
	}
	for i := range allVersions {
		for h := range files[i].hs {
			f.Add(uint8(i), uint16(h), uint16(9*h+5), []byte{0x40})
		}
	}
	f.Fuzz(func(t *testing.T, ver uint8, obj, at uint16, change []byte) {
		b := files[int(ver)%len(files)]
		rf, err := parseFile(bytes.Clone(b.b), readLimits(lim), false)
		if err != nil {
			t.Fatal(err)
		}
		rf.b = bytes.Clone(rf.b)
		p := rf.b[rf.omap[b.hs[int(obj)%len(b.hs)]]:]
		size, k, _ := readMS(p)
		if rf.ver >= r2010 {
			_, n, _ := readUMC(p[k:])
			k += n
		}
		end := k + int(size)
		for i, c := range change {
			p[k+(int(at)+i)%int(size)] ^= c
		}
		crc := crc8(crcSeedSection, p[:end])
		p[end], p[end+1] = byte(crc), byte(crc>>8)
		d, err := rf.toDrawing()
		if err != nil {
			if !errors.Is(err, ErrFormat) && !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrTooLarge) {
				t.Fatalf("unexpected error %v", err)
			}
			return
		}
		if len(d.Entities) > lim.MaxEntities {
			t.Fatalf("%d entities", len(d.Entities))
		}
		for _, e := range d.Entities {
			if !finiteEntity(e) {
				t.Fatalf("%T %+v", e, e)
			}
		}
	})
}
