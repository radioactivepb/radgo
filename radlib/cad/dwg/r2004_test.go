package dwg

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math"
	"slices"
	"sync"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// An R2004 file changes only when somebody means it to: with AutoCAD's own
// files at hand, or for something they do not touch.
func TestPinnedR2004(t *testing.T) {
	for name, c := range map[string]struct {
		d    *drawing.Drawing
		want string
	}{
		"sample": {sample(), "7c2b98a76b0841f4a17fc3149f6897417c95ef86263d1b31eab11b503cd7d011"},
		"sheets": {sheetDrawing(drawing.Inches), "1fb9c53637d1f2709cc5a68ebb22721026107fffc52092b7339c354760648a0d"},
	} {
		if s := sha256.Sum256(mustWriteAs(t, c.d, R2004)); hex.EncodeToString(s[:]) != c.want {
			t.Errorf("%s: output sha256 %x, pinned %s", name, s, c.want)
		}
	}
}

// replace gives the object with handle h of a file of R2004 or later other data.
func replace(t testing.TB, b []byte, h uint64, data []byte) []byte {
	t.Helper()
	return craft(t, b, map[uint64][]byte{h: data}, 0, 0)
}

// craft gives objects of a file of R2004 or later other data, or adds them. It adds
// n more entries to the object map, all at the start of the section, and
// makes the section size bytes long if it is shorter, with zeros that take
// no pages in the file.
func craft(t testing.TB, b []byte, objs map[uint64][]byte, n, size int) []byte {
	t.Helper()
	f, err := parseFile(b, readLimits(nil), false)
	if err != nil {
		t.Fatal(err)
	}
	secs := r2004Sections(t, b)
	var hs []uint64
	for h := range objs {
		hs = append(hs, h)
	}
	slices.Sort(hs)
	for _, s := range secs {
		switch s.name {
		case secObjects:
			for _, h := range hs {
				f.omap[h] = len(s.data)
				size := len(objs[h])
				if f.ver >= r2010 { // the size of the handles comes before the data
					_, k, err := readUMC(objs[h])
					if err != nil {
						t.Fatal(err)
					}
					size -= k
				}
				o := appendMS(nil, uint32(size))
				o = append(o, objs[h]...)
				crc := crc8(crcSeedSection, o)
				s.data = append(s.data, append(o, byte(crc), byte(crc>>8))...)
			}
		case secHandles:
			var locs []objectLoc
			for h, at := range f.omap {
				locs = append(locs, objectLoc{h, at})
			}
			slices.SortFunc(locs, func(a, b objectLoc) int { return cmp.Compare(a.handle, b.handle) })
			for i := 0; i < n; i++ {
				locs = append(locs, objectLoc{locs[len(locs)-1].handle + 1, 0})
			}
			s.data = encodeObjectMap(locs)
		}
	}
	b = mustContainerAs(t, secs, f.ver)
	if size == 0 {
		return b
	}
	r := takeApart(t, b)
	at := r.section(secObjects)
	if size <= int(le32(r.secMap[at:])) {
		return b
	}
	putLE32(r.secMap[at:], uint32(size))
	return r.file()
}

// lineHead writes the common data of a LINE of R2004 up to its colour,
// which color writes.
func lineHead(handle uint64, color func(w *bitWriter)) (*bitWriter, int) {
	w := &bitWriter{ver: R2004}
	w.bs(typeLine)
	at := w.pos()
	w.rl(0)
	w.handle(0, handle)
	w.bs(0)        // extended data
	w.bit(false)   // graphic
	w.bits(2, 2)   // in model space
	w.bl(0)        // reactors
	w.bit(true)    // no dictionary
	color(w)       //
	w.bd(1)        // linetype scale
	w.bits(0, 2)   // by layer
	w.bits(0, 2)   // plot style
	w.bs(0)        // visible
	w.rc(29)       // lineweight, by layer
	w.bit(true)    // no Z
	w.rd(0)        // from 0,0
	w.dd(5, 0)     // to 5,6
	w.rd(0)        //
	w.dd(6, 0)     //
	w.bt(0)        // no thickness
	w.beDefault()  // upright
	end := w.pos() //
	w.patch32(at, uint32(end))
	return w, end
}

func lineFile(t *testing.T) (b []byte, line, layer uint64) {
	t.Helper()
	return lineFileAs(t, R2004)
}

// lineFileAs is a file with one line on layer L, and their handles.
func lineFileAs(t testing.TB, ver Version) (b []byte, line, layer uint64) {
	t.Helper()
	type file struct {
		b           []byte
		line, layer uint64
	}
	if v, ok := lineFiles.Load(ver); ok {
		f := v.(file)
		return bytes.Clone(f.b), f.line, f.layer
	}
	b, line, layer = newLineFile(t, ver)
	lineFiles.Store(ver, file{bytes.Clone(b), line, layer})
	return b, line, layer
}

// lineFiles holds what newLineFile made, by version.
var lineFiles sync.Map

func newLineFile(t testing.TB, ver Version) (b []byte, line, layer uint64) {
	t.Helper()
	b = mustWriteAs(t, &drawing.Drawing{
		Layers:   []drawing.Layer{{Name: "L"}},
		Entities: []drawing.Entity{&drawing.Line{Style: drawing.Style{Layer: "L"}, P2: drawing.Point{X: 1}}},
	}, ver)
	f, err := readDWG(b)
	if err != nil {
		t.Fatal(err)
	}
	ms, err := f.modelSpace()
	if err != nil {
		t.Fatal(err)
	}
	h := ms.first
	if ver >= R2004 {
		h = ms.owned[0]
	}
	o, err := f.obj(h, typeLine)
	if err != nil {
		t.Fatal(err)
	}
	return b, o.handle, o.layer
}

// The forms of an entity colour that Write does not use (ENC, §2.11 p. 13):
// a transparency, and a colour of a book, whose handle comes before the
// layer's.
func TestReadEntityColor(t *testing.T) {
	t.Parallel()
	b, line, layer := lineFile(t)
	teal := drawing.Color{R: 1, G: 128, B: 129}
	for name, c := range map[string]struct {
		color func(w *bitWriter)
		book  bool
		want  drawing.Style
	}{
		"index": {func(w *bitWriter) { w.bs(30) }, false, drawing.Style{ACI: 30, Color: drawing.ACIColor(30)}},
		"true colour": {func(w *bitWriter) { w.bs(-0x8000); w.bl(0x018081) }, false,
			drawing.Style{ACI: drawing.NearestACI(teal), Color: teal, TrueColor: true}},
		"true colour with another first byte": {func(w *bitWriter) { w.bs(-0x8000 | 30); w.bl(0x55018081) }, false,
			drawing.Style{ACI: 30, Color: teal, TrueColor: true}},
		"transparency": {func(w *bitWriter) { w.bs(0x2000 | 30); w.bl(0x030000FF) }, false, drawing.Style{ACI: 30, Color: drawing.ACIColor(30)}},
		"book": {func(w *bitWriter) { w.bs(-0x8000 | 0x4000 | 0x2000 | 5); w.bl(0x018081); w.bl(0) }, true,
			drawing.Style{ACI: 5, Color: teal, TrueColor: true}},
	} {
		w, _ := lineHead(line, c.color)
		if c.book {
			w.handle(hardPointer, 0)
		}
		w.handle(hardPointer, layer)
		got, err := Read(bytes.NewReader(replace(t, b, line, w.bytes())), nil)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		c.want.Layer, c.want.Lineweight = "L", drawing.LineweightByLayer
		if l := got.Entities[0].(*drawing.Line); l.Style != c.want || l.P2 != (drawing.Point{X: 5, Y: 6}) {
			t.Errorf("%s: got %+v\nwant %+v", name, l, c.want)
		}
	}
}

// Handles counted from the object's own (§2.13 pp. 14-15) are read in R2004
// files.
func TestReadRelativeHandles(t *testing.T) {
	for _, c := range []struct {
		h    href
		want uint64
	}{{href{6, 0}, 0x101}, {href{8, 0}, 0xFF}, {href{0xA, 0x20}, 0x120}, {href{0xC, 0x20}, 0xE0}, {href{5, 0x20}, 0x20}} {
		if got := c.h.absolute(0x100); got.h != c.want || got.code > 5 {
			t.Errorf("%+v: %+v, want %#x", c.h, got, c.want)
		}
	}
	b, line, layer := lineFile(t)
	for code, h := range map[int]uint64{0xA: layer - line, 0xC: line - layer, 7: layer} {
		if code != 7 && h > 1<<40 {
			continue // the layer is on the other side
		}
		w, _ := lineHead(line, func(w *bitWriter) { w.bs(256) })
		w.handle(code, h)
		got, err := Read(bytes.NewReader(replace(t, b, line, w.bytes())), nil)
		if code == 7 {
			if !errors.Is(err, ErrUnsupported) {
				t.Errorf("code 7: %v, want ErrUnsupported", err)
			}
		} else if err != nil || got.Entities[0].EntityStyle().Layer != "L" {
			t.Errorf("code %X: %v", code, err)
		}
	}
}

// ownList returns the block record h of b with a list of owned objects of
// this count and these handles.
func ownList(t *testing.T, b []byte, h uint64, count int32, hs []uint64, blk, endblk, layout uint64) []byte {
	return rebuild(t, b, h, nil, func(w *bitWriter, o *rdObj) {
		o.main = &bitReader{b: o.main.b, p: o.main.p}
		from := o.main.p
		o.main.text()
		o.main.bit()
		o.main.bs()
		for i := 0; i < 6; i++ { // the last flag of an entry, five of a block
			o.main.bit()
		}
		copyBits(w, o.main.b, from, o.main.p)
		o.main.bl()
		w.bl(count)
		copyBits(w, o.main.b, o.main.p, o.end)
	}, func(w *bitWriter, o *rdObj) {
		w.handle(softPointer, o.owner)
		w.handle(hardPointer, 0)
		w.handle(hardOwner, blk)
		for _, h := range hs {
			w.handle(hardOwner, h)
		}
		w.handle(hardOwner, endblk)
		w.handle(hardPointer, layout)
	})
}

// ownVertices returns the polyline h of b with a list of vertices of this
// count and these handles.
func ownVertices(t *testing.T, b []byte, h uint64, count int32, hs []uint64, seqend uint64) []byte {
	return rebuild(t, b, h, nil, func(w *bitWriter, o *rdObj) {
		from := o.main.p
		r := &bitReader{b: o.main.b, p: from}
		r.bs()
		r.bs()
		r.bd()
		r.bd()
		r.bt()
		r.bd()
		r.be()
		copyBits(w, r.b, from, r.p)
		w.bl(count)
	}, func(w *bitWriter, o *rdObj) {
		w.handle(hardPointer, o.layer)
		for _, h := range hs {
			w.handle(hardOwner, h)
		}
		w.handle(hardOwner, seqend)
	})
}

// Lists of owned objects that lie are refused.
func TestReadHostileOwned(t *testing.T) {
	d := &drawing.Drawing{Entities: []drawing.Entity{
		&drawing.Polyline{Vertices: make([]drawing.Vertex, 3)}, &drawing.Line{P2: drawing.Point{X: 1}}}}
	b := mustVertices(t, d)
	f, err := readDWG(b)
	if err != nil {
		t.Fatal(err)
	}
	ms, err := f.modelSpace()
	if err != nil {
		t.Fatal(err)
	}
	_, hard, err := f.control(f.hv("BLOCK_CONTROL"), typeBlockControl, 2)
	if err != nil {
		t.Fatal(err)
	}
	space := hard[0]
	pl := ms.owned[0]
	vertex := pl + 1
	block := func(count int32, hs ...uint64) []byte {
		return ownList(t, b, space, count, hs, ms.blk, ms.endblk, ms.layout)
	}
	poly := func(count int32, hs ...uint64) []byte { return ownVertices(t, b, pl, count, hs, vertex+3) }
	v := vertex
	for name, c := range map[string]struct {
		h    uint64
		data []byte
		ok   bool
	}{
		"block as it is":         {space, block(2, ms.owned...), true},
		"block, count too large": {space, block(3, ms.owned...), false},
		"block, count huge":      {space, block(math.MaxInt32, ms.owned...), false},
		"block, count negative":  {space, block(-1, ms.owned...), false},
		"block, missing object":  {space, block(1, 0xFFFFFF), false},
		"block, null":            {space, block(1, 0), false},
		"block, control object":  {space, block(1, f.hv("LAYER_CONTROL")), false},
		"block, vertex":          {space, block(1, v), false},
		"block, itself":          {space, block(1, space), false},
		"polyline as it is":      {pl, poly(3, v, v+1, v+2), true},
		"polyline, count large":  {pl, poly(math.MaxInt32, v, v+1, v+2), false},
		"polyline, no vertex":    {pl, poly(0), false},
		"polyline, itself":       {pl, poly(1, pl), false},
		"polyline, a line":       {pl, poly(1, ms.owned[1]), false},
	} {
		_, err := Read(bytes.NewReader(replace(t, b, c.h, c.data)), nil)
		if c.ok != (err == nil) || err != nil && !errors.Is(err, ErrFormat) && !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A hatch with a gradient is refused, as other fills that are not solid.
func TestReadGradient(t *testing.T) {
	d := &drawing.Drawing{Entities: []drawing.Entity{&drawing.Hatch{Loops: [][]drawing.Vertex{{{}, {P: drawing.Point{X: 1}}, {P: drawing.Point{Y: 1}}}}}}}
	b := mustWriteAs(t, d, R2004)
	f, err := readDWG(b)
	if err != nil {
		t.Fatal(err)
	}
	ms, err := f.modelSpace()
	if err != nil {
		t.Fatal(err)
	}
	data := rebuild(t, b, ms.owned[0], nil, func(w *bitWriter, o *rdObj) {
		w.bl(1)
		w.bl(0)
		for i := 0; i < 2; i++ {
			w.bd(0)
		}
		w.bl(0)
		w.bd(0)
		w.bl(1) // colours
		w.bd(0)
		w.bs(0)
		w.bl(0x0200FF00)
		w.rc(0)
		w.text([]byte("LINEAR"))
	}, nil)
	if _, err := Read(bytes.NewReader(replace(t, b, ms.owned[0], data)), nil); !errors.Is(err, ErrUnsupported) {
		t.Errorf("%v, want ErrUnsupported", err)
	}
}
