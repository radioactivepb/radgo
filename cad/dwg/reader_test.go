package dwg

// A test-only R2000 reader written from the ODA spec, used to check the
// writer's output: every sentinel and CRC, the section locators, the
// object map, each object's framing (MS size, RL end bit, CRC), every
// handle reference, and the entities and tables, which it turns back
// into a drawing.Drawing.

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"strings"

	"git.radon.win/radon/radlib-go/cad/drawing"
)

type rdObj struct {
	typ    int
	handle uint64
	at     int
	main   *bitReader // positioned after the common header
	hs     *bitReader // handle stream
	end    int        // bit position where the handle stream starts
	size   int        // bytes after the MS size, before the CRC
	// entity common data
	entity  bool
	mode    int
	owner   uint64
	prev    uint64
	next    uint64
	nolinks bool
	color   int
	ltflags int
	ltype   uint64
	layer   uint64
	lweight int
	eed     []rdEED
}

type rdEED struct {
	app  uint64
	data []byte
}

type rdFile struct {
	b       []byte
	hdr     map[string]any
	classes map[int]string // type number -> DXF name
	objs    map[uint64]*rdObj
	omap    map[uint64]int
	measure int
	refs    []href // every handle reference seen, for resolution checks
}

// Sentinels, typed in from the spec pages for the reader (independent
// of the writer's copies).
var (
	rdSentFile     = [16]byte{0x95, 0xA0, 0x4E, 0x28, 0x99, 0x82, 0x1A, 0xE5, 0x5E, 0x41, 0xE0, 0x5F, 0x9D, 0x3A, 0x4D, 0x00} // p. 21
	rdSentHeader1  = [16]byte{0xCF, 0x7B, 0x1F, 0x23, 0xFD, 0xDE, 0x38, 0xA9, 0x5F, 0x7C, 0x68, 0xB8, 0x4E, 0x6D, 0x33, 0x5F} // p. 70
	rdSentHeader2  = [16]byte{0x30, 0x84, 0xE0, 0xDC, 0x02, 0x21, 0xC7, 0x56, 0xA0, 0x83, 0x97, 0x47, 0xB1, 0x92, 0xCC, 0xA0} // p. 80
	rdSentClasses1 = [16]byte{0x8D, 0xA1, 0xC4, 0xB8, 0xC4, 0xA9, 0xF8, 0xC5, 0xC0, 0xDC, 0xF4, 0x5F, 0xE7, 0xCF, 0xB6, 0x8A} // p. 84
	rdSentClasses2 = [16]byte{0x72, 0x5E, 0x3B, 0x47, 0x3B, 0x56, 0x07, 0x3A, 0x3F, 0x23, 0x0B, 0xA0, 0x18, 0x30, 0x49, 0x75} // p. 84
	rdSentImage1   = [16]byte{0x1F, 0x25, 0x6D, 0x07, 0xD4, 0x36, 0x28, 0x28, 0x9D, 0x57, 0xCA, 0x3F, 0x9D, 0x44, 0x10, 0x2B} // p. 90
	rdSentImage2   = [16]byte{0xE0, 0xDA, 0x92, 0xF8, 0x2B, 0xC9, 0xD7, 0xD7, 0x62, 0xA8, 0x35, 0xC0, 0x62, 0xBB, 0xEF, 0xD4} // p. 91
)

func expect(cond bool, format string, a ...any) error {
	if !cond {
		return fmt.Errorf(format, a...)
	}
	return nil
}

func le32(b []byte) uint32 { return binary.LittleEndian.Uint32(b) }

// readDWG parses a whole R2000 file.
func readDWG(b []byte) (*rdFile, error) {
	f := &rdFile{b: b, classes: map[int]string{}, objs: map[uint64]*rdObj{}, omap: map[uint64]int{}}
	if len(b) < 0x58 {
		return nil, fmt.Errorf("file too short")
	}
	// §3.2.1: version ID, six zeros and a one.
	if string(b[:6]) != "AC1015" {
		return nil, fmt.Errorf("version %q", b[:6])
	}
	if !bytes.Equal(b[6:13], []byte{0, 0, 0, 0, 0, 0, 1}) {
		return nil, fmt.Errorf("bytes 6-12 % x", b[6:13])
	}
	imageAt := int(le32(b[0x0D:]))
	n := int(le32(b[0x15:]))
	if n != 5 {
		return nil, fmt.Errorf("%d section locators", n)
	}
	type rec struct{ at, size int }
	recs := map[int]rec{}
	p := 0x19
	for i := 0; i < n; i++ {
		recs[int(b[p])] = rec{int(le32(b[p+1:])), int(le32(b[p+5:]))}
		p += 9
	}
	// §3.2.6: CRC from the start of the file, seed 0, XOR 0x3CC4.
	if got := crc8(0, b[:p]) ^ 0x3CC4; got != binary.LittleEndian.Uint16(b[p:]) {
		return nil, fmt.Errorf("file header CRC")
	}
	if !bytes.Equal(b[p+2:p+18], rdSentFile[:]) {
		return nil, fmt.Errorf("file header sentinel")
	}
	for i := 0; i < 5; i++ {
		r, ok := recs[i]
		if !ok || r.at < 0 || r.size < 0 || r.at+r.size > len(b) {
			return nil, fmt.Errorf("locator %d out of range: %+v", i, r)
		}
	}

	// §9: the header variables section.
	hd, err := sentinelSection(b, recs[0].at, recs[0].size, rdSentHeader1, rdSentHeader2)
	if err != nil {
		return nil, fmt.Errorf("header: %w", err)
	}
	if f.hdr, err = readHeaderVars(hd); err != nil {
		return nil, err
	}

	// §10.1: classes.
	cd, err := sentinelSection(b, recs[1].at, recs[1].size, rdSentClasses1, rdSentClasses2)
	if err != nil {
		return nil, fmt.Errorf("classes: %w", err)
	}
	cr := &bitReader{b: cd}
	for len(cd)*8-cr.p >= 8*8 && cr.err == nil {
		num := int(cr.bs())
		cr.bs() // version
		cr.text()
		cr.text()
		dxf := cr.text()
		cr.bit()
		id := cr.bs()
		if id != 0x1F2 && id != 0x1F3 {
			return nil, fmt.Errorf("class %d item class id %#x", num, id)
		}
		f.classes[num] = dxf
	}
	if cr.err != nil {
		return nil, fmt.Errorf("classes: %w", cr.err)
	}

	// §23.1: object map.
	om := b[recs[2].at : recs[2].at+recs[2].size]
	var lastH uint64
	lastLoc := 0
	for {
		if len(om) < 4 {
			return nil, fmt.Errorf("object map truncated")
		}
		size := int(om[0])<<8 | int(om[1])
		if size < 2 || size > 2032 || size+2 > len(om) {
			return nil, fmt.Errorf("object map section size %d", size)
		}
		crcWant := uint16(om[size])<<8 | uint16(om[size+1])
		if crc8(0xC0C1, om[:size]) != crcWant {
			return nil, fmt.Errorf("object map CRC")
		}
		data := om[2:size]
		for len(data) > 0 {
			dh, k, err := readMC(data)
			if err != nil || dh <= 0 {
				return nil, fmt.Errorf("object map handle offset %d %v", dh, err)
			}
			data = data[k:]
			dl, k, err := readMC(data)
			if err != nil {
				return nil, fmt.Errorf("object map location: %v", err)
			}
			data = data[k:]
			lastH += uint64(dh)
			lastLoc += int(dl)
			f.omap[lastH] = lastLoc
		}
		om = om[size+2:]
		if size == 2 {
			break
		}
	}
	if len(om) != 0 {
		return nil, fmt.Errorf("%d bytes after the object map", len(om))
	}

	// §25: unknown section.
	unk := b[recs[3].at : recs[3].at+recs[3].size]
	if len(unk) != 53 || le32(unk) != 0 || int(le32(unk[4:])) != len(f.omap)+3 {
		return nil, fmt.Errorf("unknown section % x", unk[:8])
	}
	objStart := int(le32(unk[16:]))

	// §22: template.
	tp := b[recs[4].at : recs[4].at+recs[4].size]
	if len(tp) != 4 || tp[0] != 0 || tp[1] != 0 {
		return nil, fmt.Errorf("template % x", tp)
	}
	f.measure = int(binary.LittleEndian.Uint16(tp[2:]))

	// §14.2: preview area.
	if imageAt != 0 {
		if imageAt+37 > len(b) || !bytes.Equal(b[imageAt:imageAt+16], rdSentImage1[:]) ||
			b[imageAt+20] != 0 || !bytes.Equal(b[imageAt+21:imageAt+37], rdSentImage2[:]) {
			return nil, fmt.Errorf("preview area")
		}
	}

	// §20: objects.
	minAt := len(b)
	for h, at := range f.omap {
		o, err := f.readObject(at)
		if err != nil {
			return nil, fmt.Errorf("object %X at %#x: %w", h, at, err)
		}
		if o.handle != h {
			return nil, fmt.Errorf("object at %#x has handle %X, map says %X", at, o.handle, h)
		}
		f.objs[h] = o
		if at < minAt {
			minAt = at
		}
	}
	if len(f.omap) > 0 && minAt != objStart {
		return nil, fmt.Errorf("objects start at %#x, unknown section says %#x", minAt, objStart)
	}
	seed := f.hdr["HANDSEED"].(uint64)
	for h := range f.objs {
		if h >= seed {
			return nil, fmt.Errorf("handle %X not below HANDSEED %X", h, seed)
		}
	}
	return f, nil
}

// sentinelSection checks a section framed by sentinels with an RL size
// and a CRC seeded 0xC0C1 over size and data, and returns the data.
func sentinelSection(b []byte, at, size int, start, end [16]byte) ([]byte, error) {
	s := b[at : at+size]
	if len(s) < 38 || !bytes.Equal(s[:16], start[:]) {
		return nil, fmt.Errorf("start sentinel")
	}
	n := int(le32(s[16:]))
	if 16+4+n+2+16 != len(s) {
		return nil, fmt.Errorf("size %d does not match locator size %d", n, len(s))
	}
	if crc8(0xC0C1, s[16:20+n]) != binary.LittleEndian.Uint16(s[20+n:]) {
		return nil, fmt.Errorf("CRC")
	}
	if !bytes.Equal(s[22+n:], end[:]) {
		return nil, fmt.Errorf("end sentinel")
	}
	return s[20 : 20+n], nil
}

// readObject parses the framing of the object at file offset at.
func (f *rdFile) readObject(at int) (*rdObj, error) {
	b := f.b
	if at < 0 || at >= len(b) {
		return nil, fmt.Errorf("offset out of range")
	}
	size, k, err := readMS(b[at:])
	if err != nil {
		return nil, err
	}
	start := at + k
	if start+int(size)+2 > len(b) {
		return nil, fmt.Errorf("size %d past the end", size)
	}
	if crc8(0xC0C1, b[at:start+int(size)]) != binary.LittleEndian.Uint16(b[start+int(size):]) {
		return nil, fmt.Errorf("CRC")
	}
	data := b[start : start+int(size)]
	r := &bitReader{b: data}
	o := &rdObj{at: at, size: int(size), main: r}
	o.typ = int(r.bs())
	o.end = int(r.rl())
	h := r.handle()
	if h.code != 0 {
		return nil, fmt.Errorf("handle code %d", h.code)
	}
	o.handle = h.h
	// Extended data (§28).
	for {
		n := int(r.bs())
		if n == 0 || r.err != nil {
			break
		}
		app := r.handle()
		o.eed = append(o.eed, rdEED{app.h, r.raw(n)})
		f.refs = append(f.refs, app)
	}
	if o.end > len(data)*8 || o.end < r.p {
		return nil, fmt.Errorf("end bit %d outside %d..%d", o.end, r.p, len(data)*8)
	}
	o.hs = &bitReader{b: data, p: o.end}
	isEntity := o.typ < 0x2A && o.typ != 0 || (o.typ >= 500 && f.classIsEntity(o.typ))
	switch o.typ {
	case 0x2C, 0x2D, 0x2E, 0x2F, 0x4D, 0x4E:
		isEntity = true
	}
	if isEntity {
		o.entity = true
		if r.bit() {
			return nil, fmt.Errorf("graphic image present")
		}
		o.mode = r.bb()
		if nr := r.bl(); nr != 0 {
			return nil, fmt.Errorf("%d reactors", nr)
		}
		o.nolinks = r.bit()
		o.color = int(r.bs())
		if s := r.bd(); s != 1 {
			return nil, fmt.Errorf("linetype scale %v", s)
		}
		o.ltflags = r.bb()
		if ps := r.bb(); ps != 0 {
			return nil, fmt.Errorf("plot style flags %d", ps)
		}
		if inv := r.bs(); inv != 0 {
			return nil, fmt.Errorf("invisible %d", inv)
		}
		o.lweight = int(r.rc())
		hs := o.hs
		if o.mode == 0 {
			o.owner = f.ref(hs, 4).h
		}
		f.ref(hs, 3)
		if !o.nolinks {
			o.prev = f.ref(hs, 4).h
			o.next = f.ref(hs, 4).h
		}
		o.layer = f.ref(hs, 5).h
		if o.ltflags == 3 {
			o.ltype = f.ref(hs, 5).h
		}
	} else {
		if nr := r.bl(); nr != 0 {
			return nil, fmt.Errorf("%d reactors", nr)
		}
		o.owner = f.ref(o.hs, 4).h
		if x := f.ref(o.hs, 3); x.h != 0 {
			return nil, fmt.Errorf("xdictionary %X", x.h)
		}
	}
	return o, r.err
}

func (f *rdFile) classIsEntity(typ int) bool { return f.classes[typ] == "HATCH" }

// ref reads a handle reference with the expected code (absolute codes
// 2-5 only, which is all the writer emits) and records it.
func (f *rdFile) ref(r *bitReader, code int) href {
	h := r.handle()
	if r.err == nil && h.code != code {
		r.fail(fmt.Errorf("handle code %d, want %d", h.code, code))
	}
	f.refs = append(f.refs, h)
	return h
}

// done checks that the main stream ended at the handle stream and the
// handle stream ended in the last byte.
func (o *rdObj) done() error {
	if o.main.err != nil {
		return o.main.err
	}
	if o.hs.err != nil {
		return o.hs.err
	}
	if o.main.p != o.end {
		return fmt.Errorf("type %#x: data ends at bit %d, RL says %d", o.typ, o.main.p, o.end)
	}
	if pad := o.size*8 - o.hs.p; pad < 0 || pad > 7 {
		return fmt.Errorf("type %#x: %d bits after the handles", o.typ, pad)
	}
	return nil
}

// readHeaderVars reads the R2000 header variables (§9 pp. 70-80).
func readHeaderVars(d []byte) (map[string]any, error) {
	r := &bitReader{b: d}
	v := map[string]any{}
	if x := r.bd(); x != 412148564080.0 {
		return nil, fmt.Errorf("header unknown 1: %v", x)
	}
	r.bd()
	r.bd()
	r.bd()
	for i := 0; i < 4; i++ {
		r.text()
	}
	r.bl()
	r.bl()
	r.handle() // current viewport entity header
	for i := 0; i < 20; i++ {
		r.bit() // DIMASO .. PELLIPSE
	}
	for i := 0; i < 27; i++ {
		r.bs() // PROXYGRAPHICS .. TEXTQLTY
	}
	for i := 0; i < 21; i++ {
		r.bd() // LTSCALE .. CELTSCALE
	}
	r.text() // MENUNAME
	for i := 0; i < 8; i++ {
		r.bl() // dates
	}
	v["CECOLOR"] = int(r.bs())
	seed := r.handle()
	v["HANDSEED"] = seed.h
	for _, n := range []string{"CLAYER", "TEXTSTYLE", "CELTYPE", "DIMSTYLE", "CMLSTYLE"} {
		v[n] = r.handle().h
	}
	r.bd() // PSVPSCALE
	space := func(prefix string) {
		r.bd3r()
		v[prefix+"EXTMIN"] = r.bd3r()
		v[prefix+"EXTMAX"] = r.bd3r()
		r.rd()
		r.rd()
		r.rd()
		r.rd()
		r.bd()
		r.bd3r()
		r.bd3r()
		r.bd3r()
		r.handle()
		r.handle()
		r.bs()
		r.handle()
		for i := 0; i < 6; i++ {
			r.bd3r()
		}
	}
	space("P")
	space("")
	r.text() // DIMPOST
	r.text() // DIMAPOST
	for i := 0; i < 9; i++ {
		r.bd()
	}
	for i := 0; i < 6; i++ {
		r.bit()
	}
	for i := 0; i < 3; i++ {
		r.bs()
	}
	for i := 0; i < 8; i++ {
		r.bd()
	}
	r.bd()  // DIMALTRND
	r.bit() // DIMALT
	r.bs()  // DIMALTD
	for i := 0; i < 4; i++ {
		r.bit()
	}
	for i := 0; i < 3; i++ {
		r.bs() // DIMCLRD/E/T
	}
	for i := 0; i < 11; i++ {
		r.bs() // DIMADEC .. DIMJUST
	}
	r.bit()
	r.bit()
	for i := 0; i < 4; i++ {
		r.bs()
	}
	r.bit()
	r.bs() // DIMATFIT
	v["DIMTXSTY"] = r.handle().h
	for i := 0; i < 4; i++ {
		r.handle()
	}
	r.bs()
	r.bs() // DIMLWD, DIMLWE
	for _, n := range []string{"BLOCK_CONTROL", "LAYER_CONTROL", "STYLE_CONTROL", "LTYPE_CONTROL", "VIEW_CONTROL", "UCS_CONTROL", "VPORT_CONTROL", "APPID_CONTROL", "DIMSTYLE_CONTROL", "VPENT_CONTROL", "DICT_GROUP", "DICT_MLINESTYLE", "DICT_NAMED"} {
		v[n] = r.handle().h
	}
	r.bs()
	r.bs()
	r.text()
	r.text()
	for _, n := range []string{"DICT_LAYOUTS", "DICT_PLOTSETTINGS", "DICT_PLOTSTYLES"} {
		v[n] = r.handle().h
	}
	v["FLAGS"] = int(r.bl())
	v["INSUNITS"] = int(r.bs())
	if r.bs() == 3 {
		r.handle()
	}
	v["FINGERPRINTGUID"] = r.text()
	v["VERSIONGUID"] = r.text()
	for _, n := range []string{"BR_PAPER", "BR_MODEL", "LT_BYLAYER", "LT_BYBLOCK", "LT_CONTINUOUS"} {
		v[n] = r.handle().h
	}
	for i := 0; i < 4; i++ {
		r.bs()
	}
	if r.err != nil {
		return nil, fmt.Errorf("header variables: %w", r.err)
	}
	if left := len(d)*8 - r.p; left < 0 || left > 7 {
		return nil, fmt.Errorf("header variables: %d bits left over", left)
	}
	return v, nil
}

func (r *bitReader) bd3r() [3]float64 { return [3]float64{r.bd(), r.bd(), r.bd()} }

// obj returns the object with handle h or an error.
func (f *rdFile) obj(h uint64, typ int) (*rdObj, error) {
	o, ok := f.objs[h]
	if !ok {
		return nil, fmt.Errorf("no object %X", h)
	}
	if typ >= 0 && o.typ != typ {
		return nil, fmt.Errorf("object %X has type %#x, want %#x", h, o.typ, typ)
	}
	// Each object is decoded once; re-reading re-parses from scratch.
	return f.readObject(o.at)
}

// control reads a table control object: the counted entries (soft
// owner) and extra hard-owned entries.
func (f *rdFile) control(h uint64, typ, extra int) (entries, hard []uint64, err error) {
	o, err := f.obj(h, typ)
	if err != nil {
		return nil, nil, err
	}
	if o.owner != 0 {
		return nil, nil, fmt.Errorf("control %X owner %X", h, o.owner)
	}
	n := int(o.main.bl())
	for i := 0; i < n; i++ {
		entries = append(entries, f.ref(o.hs, 2).h)
	}
	for i := 0; i < extra; i++ {
		hard = append(hard, f.ref(o.hs, 3).h)
	}
	return entries, hard, o.done()
}

func (f *rdFile) tableEntry(o *rdObj, owner uint64) string {
	name := o.main.text()
	o.main.bit()
	if x := o.main.bs(); x != 0 {
		o.main.fail(fmt.Errorf("xrefindex+1 %d", x))
	}
	o.main.bit()
	if o.owner != owner {
		o.main.fail(fmt.Errorf("entry %q owner %X, want %X", name, o.owner, owner))
	}
	return name
}

// toDrawing decodes the tables and model space entities.
func (f *rdFile) toDrawing() (*drawing.Drawing, error) {
	d := &drawing.Drawing{}
	hv := f.hdr
	switch hv["INSUNITS"].(int) {
	case 1:
		d.Units = drawing.Inches
	case 0:
		d.Units = drawing.Points
	case 4:
		d.Units = drawing.Millimeters
	default:
		return nil, fmt.Errorf("INSUNITS %d", hv["INSUNITS"])
	}
	if (d.Units == drawing.Millimeters) != (f.measure == 1) {
		return nil, fmt.Errorf("MEASUREMENT %d for units %v", f.measure, d.Units)
	}
	mn, mx := hv["EXTMIN"].([3]float64), hv["EXTMAX"].([3]float64)
	d.Min, d.Max = drawing.Point{X: mn[0], Y: mn[1]}, drawing.Point{X: mx[0], Y: mx[1]}

	// Layers.
	lc := hv["LAYER_CONTROL"].(uint64)
	ents, _, err := f.control(lc, typeLayer-1, 0)
	if err != nil {
		return nil, err
	}
	layers := map[uint64]string{}
	for _, h := range ents {
		o, err := f.obj(h, typeLayer)
		if err != nil {
			return nil, err
		}
		name := f.tableEntry(o, lc)
		flags := int(o.main.bs())
		if flags&1 != 0 || flags&8 != 0 {
			return nil, fmt.Errorf("layer %q flags %#x", name, flags)
		}
		aci := int(o.main.bs())
		f.ref(o.hs, 5) // xref block
		if ps := f.ref(o.hs, 5); ps.h != hv["DICT_PLOTSTYLES"].(uint64)+1 {
			// The writer puts the placeholder right after the plot
			// style dictionary.
			return nil, fmt.Errorf("layer %q plot style %X", name, ps.h)
		}
		if lt := f.ref(o.hs, 5); lt.h != hv["LT_CONTINUOUS"].(uint64) {
			return nil, fmt.Errorf("layer %q linetype %X", name, lt.h)
		}
		if err := o.done(); err != nil {
			return nil, fmt.Errorf("layer %q: %w", name, err)
		}
		layers[h] = name
		d.Layers = append(d.Layers, drawing.Layer{Name: name, Color: drawing.ACIColor(aci)})
	}

	// Text styles.
	sc := hv["STYLE_CONTROL"].(uint64)
	ents, _, err = f.control(sc, typeStyle-1, 0)
	if err != nil {
		return nil, err
	}
	styles := map[uint64]string{}
	for _, h := range ents {
		o, err := f.obj(h, typeStyle)
		if err != nil {
			return nil, err
		}
		ts := drawing.TextStyle{Name: f.tableEntry(o, sc)}
		m := o.main
		m.bit()
		m.bit()
		m.bd()
		m.bd()
		m.bd()
		m.rc()
		m.bd()
		ts.FontFile = m.text()
		m.text()
		f.ref(o.hs, 5)
		if err := o.done(); err != nil {
			return nil, fmt.Errorf("style %q: %w", ts.Name, err)
		}
		for _, e := range o.eed {
			// §28: 1000 string (code 0, length, code page, bytes),
			// then 1071 long (code 71, 4 bytes).
			p := e.data
			if len(p) < 4 || p[0] != 0 || len(p) < 4+int(p[1])+5 || p[4+int(p[1])] != 71 {
				return nil, fmt.Errorf("style %q EED % x", ts.Name, p)
			}
			ts.Family = string(p[4 : 4+int(p[1])])
			fl := le32(p[5+int(p[1]):])
			ts.Bold = fl&0x2000000 != 0
			ts.Italic = fl&0x1000000 != 0
		}
		styles[h] = ts.Name
		d.TextStyles = append(d.TextStyles, ts)
	}

	// Linetypes: Continuous and the drawing's, then BYBLOCK, BYLAYER.
	ltc := hv["LTYPE_CONTROL"].(uint64)
	ents, hard, err := f.control(ltc, typeLtype-1, 2)
	if err != nil {
		return nil, err
	}
	if hard[0] != hv["LT_BYBLOCK"].(uint64) || hard[1] != hv["LT_BYLAYER"].(uint64) {
		return nil, fmt.Errorf("ltype control hard entries %X", hard)
	}
	ltypes := map[uint64]string{}
	for _, h := range append(ents, hard...) {
		o, err := f.obj(h, typeLtype)
		if err != nil {
			return nil, err
		}
		lt := drawing.Linetype{Name: f.tableEntry(o, ltc)}
		m := o.main
		lt.Description = m.text()
		total := m.bd()
		if m.rc() != 'A' {
			return nil, fmt.Errorf("ltype alignment")
		}
		nd := int(m.rc())
		sum := 0.0
		for i := 0; i < nd; i++ {
			v := m.bd()
			lt.Pattern = append(lt.Pattern, v)
			sum += math.Abs(v)
			m.bs()
			m.rd()
			m.rd()
			m.bd()
			m.bd()
			m.bs()
		}
		if math.Abs(sum-total) > 1e-9*math.Max(1, sum) {
			return nil, fmt.Errorf("ltype %q pattern length %v, dashes sum %v", lt.Name, total, sum)
		}
		m.raw(256)
		f.ref(o.hs, 5)
		for i := 0; i < nd; i++ {
			f.ref(o.hs, 5)
		}
		if err := o.done(); err != nil {
			return nil, fmt.Errorf("ltype %q: %w", lt.Name, err)
		}
		ltypes[h] = lt.Name
		switch strings.ToUpper(lt.Name) {
		case "BYLAYER", "BYBLOCK", "CONTINUOUS":
		default:
			d.Linetypes = append(d.Linetypes, lt)
		}
	}

	// Model space: the block record's first..last entities.
	ms := hv["BR_MODEL"].(uint64)
	bc := hv["BLOCK_CONTROL"].(uint64)
	ents, hard, err = f.control(bc, typeBlockControl, 2)
	if err != nil {
		return nil, err
	}
	if len(ents) != 0 || hard[0] != ms || hard[1] != hv["BR_PAPER"].(uint64) {
		return nil, fmt.Errorf("block control entries %X %X", ents, hard)
	}
	br, err := f.obj(ms, typeBlockHeader)
	if err != nil {
		return nil, err
	}
	if name := f.tableEntry(br, bc); name != "*Model_Space" {
		return nil, fmt.Errorf("model space record %q", name)
	}
	for i := 0; i < 5; i++ {
		br.main.bit()
	}
	br.main.bd3r()
	br.main.text()
	for br.main.rc() != 0 && br.main.err == nil {
	}
	br.main.text()
	if n := br.main.bl(); n != 0 {
		return nil, fmt.Errorf("preview size %d", n)
	}
	f.ref(br.hs, 5)
	blk := f.ref(br.hs, 3).h
	first := f.ref(br.hs, 4).h
	last := f.ref(br.hs, 4).h
	endblk := f.ref(br.hs, 3).h
	layout := f.ref(br.hs, 5).h
	if err := br.done(); err != nil {
		return nil, fmt.Errorf("model space record: %w", err)
	}
	for _, h := range []uint64{blk, endblk} {
		o, err := f.obj(h, -1)
		if err != nil {
			return nil, err
		}
		if o.mode != 2 {
			return nil, fmt.Errorf("BLOCK/ENDBLK mode %d", o.mode)
		}
		if o.typ == typeBlock {
			if s := o.main.text(); s != "*Model_Space" {
				return nil, fmt.Errorf("BLOCK name %q", s)
			}
		}
		if err := o.done(); err != nil {
			return nil, err
		}
	}
	if lo, err := f.obj(layout, -1); err != nil || f.classes[lo.typ] != "LAYOUT" {
		return nil, fmt.Errorf("model space layout %X: %v", layout, err)
	}

	var prev uint64
	for h := first; h != 0; {
		o, err := f.obj(h, -1)
		if err != nil {
			return nil, err
		}
		if !o.entity || o.mode != 2 || o.prev != prev {
			return nil, fmt.Errorf("entity %X: mode %d prev %X, want 2 and %X", h, o.mode, o.prev, prev)
		}
		e, err := f.entity(o, layers, ltypes, styles)
		if err != nil {
			return nil, fmt.Errorf("entity %X: %w", h, err)
		}
		d.Entities = append(d.Entities, e)
		if h == last {
			if o.next != 0 {
				return nil, fmt.Errorf("last entity has next %X", o.next)
			}
			break
		}
		prev, h = h, o.next
		if len(d.Entities) > len(f.objs) {
			return nil, fmt.Errorf("entity list loops")
		}
	}
	if first == 0 && last != 0 || first != 0 && len(d.Entities) == 0 {
		return nil, fmt.Errorf("first/last %X/%X", first, last)
	}
	return d, nil
}

// style fills a drawing.Style from the common entity data.
func (f *rdFile) style(o *rdObj, layers, ltypes map[uint64]string) (drawing.Style, error) {
	var st drawing.Style
	name, ok := layers[o.layer]
	if !ok {
		return st, fmt.Errorf("layer %X not in the layer table", o.layer)
	}
	if name != "0" {
		st.Layer = name
	}
	switch o.color {
	case 0:
		st.ACI = drawing.ACIByBlock
	default:
		st.ACI = o.color
	}
	switch o.ltflags {
	case 0:
	case 1:
		st.Linetype = "ByBlock"
	case 2:
		st.Linetype = "Continuous"
	case 3:
		lt, ok := ltypes[o.ltype]
		if !ok {
			return st, fmt.Errorf("linetype %X not in the table", o.ltype)
		}
		st.Linetype = lt
	}
	switch o.lweight {
	case lwCodeByLayer:
		st.Lineweight = drawing.LineweightByLayer
	case lwCodeByBlock:
		st.Lineweight = drawing.LineweightByBlock
	case lwCodeDefault:
	case 0:
		st.Hairline = true
	default:
		w := drawing.Lineweights()
		if o.lweight >= len(w) {
			return st, fmt.Errorf("lineweight code %d", o.lweight)
		}
		st.Lineweight = w[o.lweight]
	}
	return st, nil
}

func deg(r float64) float64 { return r * 180 / math.Pi }

// entity decodes one model space entity.
func (f *rdFile) entity(o *rdObj, layers, ltypes, styles map[uint64]string) (drawing.Entity, error) {
	st, err := f.style(o, layers, ltypes)
	if err != nil {
		return nil, err
	}
	m := o.main
	var e drawing.Entity
	switch {
	case o.typ == typeLine:
		if !m.bit() {
			return nil, fmt.Errorf("line with Z")
		}
		x1 := m.rd()
		x2 := m.dd(x1)
		y1 := m.rd()
		y2 := m.dd(y1)
		if m.bt() != 0 || m.be() != [3]float64{0, 0, 1} {
			return nil, fmt.Errorf("line thickness/extrusion")
		}
		e = &drawing.Line{Style: st, P1: drawing.Point{X: x1, Y: y1}, P2: drawing.Point{X: x2, Y: y2}}
	case o.typ == typeCircle, o.typ == typeArc:
		c := m.bd3r()
		r := m.bd()
		if m.bt() != 0 || m.be() != [3]float64{0, 0, 1} || c[2] != 0 {
			return nil, fmt.Errorf("circle thickness/extrusion/z")
		}
		if o.typ == typeCircle {
			e = &drawing.Circle{Style: st, Center: drawing.Point{X: c[0], Y: c[1]}, Radius: r}
		} else {
			a1, a2 := m.bd(), m.bd()
			if a1 < 0 || a1 >= 2*math.Pi || a2 < 0 || a2 >= 2*math.Pi {
				return nil, fmt.Errorf("arc angles %v %v", a1, a2)
			}
			e = &drawing.Arc{Style: st, Center: drawing.Point{X: c[0], Y: c[1]}, Radius: r, StartAngle: deg(a1), EndAngle: deg(a2)}
		}
	case o.typ == typeEllipse:
		c, ax, ex := m.bd3r(), m.bd3r(), m.bd3r()
		if ex != [3]float64{0, 0, 1} || c[2] != 0 || ax[2] != 0 {
			return nil, fmt.Errorf("ellipse 3D values")
		}
		e = &drawing.Ellipse{Style: st, Center: drawing.Point{X: c[0], Y: c[1]}, MajorAxis: drawing.Point{X: ax[0], Y: ax[1]}, Ratio: m.bd(), StartParam: m.bd(), EndParam: m.bd()}
	case o.typ == typeSpline:
		if sc := m.bl(); sc != 1 {
			return nil, fmt.Errorf("spline scenario %d", sc)
		}
		s := &drawing.Spline{Style: st, Degree: int(m.bl())}
		if m.bit() {
			return nil, fmt.Errorf("rational spline")
		}
		s.Closed = m.bit()
		m.bit()
		m.bd()
		m.bd()
		nk, nc := int(m.bl()), int(m.bl())
		if nk < 0 || nc < 0 || nk > m.left()/2 || nc > m.left()/6 {
			return nil, fmt.Errorf("spline counts %d %d", nk, nc)
		}
		if m.bit() {
			return nil, fmt.Errorf("spline weights")
		}
		for i := 0; i < nk; i++ {
			s.Knots = append(s.Knots, m.bd())
		}
		for i := 0; i < nc; i++ {
			p := m.bd3r()
			s.ControlPoints = append(s.ControlPoints, drawing.Point{X: p[0], Y: p[1]})
		}
		e = s
	case o.typ == typeText:
		t := &drawing.Text{Style: st}
		fl := m.rc()
		if fl&1 == 0 {
			m.rd()
		}
		t.Insert = drawing.Point{X: m.rd(), Y: m.rd()}
		if fl&2 == 0 {
			t.Align.X = m.dd(t.Insert.X)
			t.Align.Y = m.dd(t.Insert.Y)
		}
		m.be()
		m.bt()
		if fl&4 == 0 {
			t.Oblique = deg(m.rd())
		}
		if fl&8 == 0 {
			t.Rotation = deg(m.rd())
		}
		t.Height = m.rd()
		t.WidthScale = 1
		if fl&0x10 == 0 {
			t.WidthScale = m.rd()
		}
		t.Value = m.text()
		if fl&0x20 == 0 {
			m.bs()
		}
		if fl&0x40 == 0 {
			t.HAlign = drawing.HAlign(m.bs())
		}
		if fl&0x80 == 0 {
			t.VAlign = drawing.VAlign(m.bs())
		}
		sh := f.ref(o.hs, 5).h
		name, ok := styles[sh]
		if !ok {
			return nil, fmt.Errorf("text style %X not in the table", sh)
		}
		if name != "Standard" {
			t.TextStyle = name
		}
		e = t
	case o.typ == typePolyline2D:
		p := &drawing.Polyline{Style: st}
		fl := m.bs()
		p.Closed = fl&1 != 0
		m.bs()
		w1, w2 := m.bd(), m.bd()
		m.bt()
		m.bd()
		m.be()
		if w1 != w2 {
			return nil, fmt.Errorf("polyline widths %v %v", w1, w2)
		}
		p.LineWidth = w1
		firstV, lastV := f.ref(o.hs, 4).h, f.ref(o.hs, 4).h
		seq := f.ref(o.hs, 3).h
		var prev uint64
		for h := firstV; ; {
			v, err := f.obj(h, typeVertex2D)
			if err != nil {
				return nil, err
			}
			if v.mode != 0 || v.owner != o.handle || v.prev != prev || v.layer != o.layer || v.color != o.color {
				return nil, fmt.Errorf("vertex %X links", h)
			}
			vm := v.main
			vm.rc()
			pt := vm.bd3r()
			sw := vm.bd()
			if sw < 0 {
				if -sw != w1 {
					return nil, fmt.Errorf("vertex width %v", sw)
				}
			} else if ew := vm.bd(); sw != w1 || ew != w1 {
				return nil, fmt.Errorf("vertex widths %v %v", sw, ew)
			}
			bulge := vm.bd()
			vm.bd()
			if err := v.done(); err != nil {
				return nil, err
			}
			p.Vertices = append(p.Vertices, drawing.Vertex{P: drawing.Point{X: pt[0], Y: pt[1]}, Bulge: bulge})
			if h == lastV {
				if v.next != 0 {
					return nil, fmt.Errorf("last vertex next %X", v.next)
				}
				break
			}
			prev, h = h, v.next
			if len(p.Vertices) > len(f.objs) {
				return nil, fmt.Errorf("vertex list loops")
			}
		}
		so, err := f.obj(seq, typeSeqend)
		if err != nil {
			return nil, err
		}
		if so.mode != 0 || so.owner != o.handle {
			return nil, fmt.Errorf("seqend owner")
		}
		if err := so.done(); err != nil {
			return nil, err
		}
		e = p
	case f.classes[o.typ] == "HATCH":
		h := &drawing.Hatch{Style: st}
		m.bd()
		if m.bd3r() != [3]float64{0, 0, 1} {
			return nil, fmt.Errorf("hatch extrusion")
		}
		if s := m.text(); s != "SOLID" {
			return nil, fmt.Errorf("hatch name %q", s)
		}
		if !m.bit() || m.bit() {
			return nil, fmt.Errorf("hatch not solid or associative")
		}
		np := int(m.bl())
		if np < 1 || np > m.left() {
			return nil, fmt.Errorf("hatch paths %d", np)
		}
		for i := 0; i < np; i++ {
			if fl := m.bl(); fl&2 == 0 {
				return nil, fmt.Errorf("hatch path flag %d", fl)
			}
			bulges := m.bit()
			if !m.bit() {
				return nil, fmt.Errorf("open hatch path")
			}
			ns := int(m.bl())
			if ns < 0 || ns > m.left()/8 {
				return nil, fmt.Errorf("hatch path segments %d", ns)
			}
			var loop []drawing.Vertex
			for k := 0; k < ns; k++ {
				v := drawing.Vertex{P: drawing.Point{X: m.rd(), Y: m.rd()}}
				if bulges {
					v.Bulge = m.bd()
				}
				loop = append(loop, v)
			}
			if nb := m.bl(); nb != 0 {
				return nil, fmt.Errorf("boundary handles %d", nb)
			}
			h.Loops = append(h.Loops, loop)
		}
		if m.bs() != 0 || m.bs() != 1 || m.bl() != 0 {
			return nil, fmt.Errorf("hatch style/pattern/seeds")
		}
		e = h
	default:
		return nil, fmt.Errorf("unexpected entity type %#x", o.typ)
	}
	if err := o.done(); err != nil {
		return nil, err
	}
	return e, nil
}

// left returns the number of unread bits.
func (r *bitReader) left() int { return len(r.b)*8 - r.p }
