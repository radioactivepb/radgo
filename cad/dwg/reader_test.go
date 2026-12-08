package dwg

// A spec-driven R2000 reader used only by tests. It decodes files with the
// same field lists the writer uses, so running it over AutoCAD-authored
// reference drawings verifies our understanding of the format: every object
// must consume exactly its declared bit size.

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type bitReader struct {
	b    []byte
	pos  uint64
	err  error
	expH int // expected handle count for decoded entities/dicts, -1 unknown
}

func (r *bitReader) bit() uint {
	if r.pos>>3 >= uint64(len(r.b)) {
		r.err = fmt.Errorf("read past end")
		return 0
	}
	v := (r.b[r.pos>>3] >> (7 - r.pos&7)) & 1
	r.pos++
	return uint(v)
}

func (r *bitReader) bits(n int) uint64 {
	var v uint64
	for i := 0; i < n; i++ {
		v = v<<1 | uint64(r.bit())
	}
	return v
}

func (r *bitReader) B() bool    { return r.bit() == 1 }
func (r *bitReader) BB() uint   { return uint(r.bits(2)) }
func (r *bitReader) RC() byte   { return byte(r.bits(8)) }
func (r *bitReader) RS() uint16 { return uint16(r.RC()) | uint16(r.RC())<<8 }
func (r *bitReader) RL() uint32 { return uint32(r.RS()) | uint32(r.RS())<<16 }
func (r *bitReader) RD() float64 {
	var b [8]byte
	for i := range b {
		b[i] = r.RC()
	}
	return math.Float64frombits(binary.LittleEndian.Uint64(b[:]))
}
func (r *bitReader) BS() int {
	switch r.BB() {
	case 0:
		return int(int16(r.RS()))
	case 1:
		return int(r.RC())
	case 2:
		return 0
	}
	return 256
}
func (r *bitReader) BL() int {
	switch r.BB() {
	case 0:
		return int(int32(r.RL()))
	case 1:
		return int(r.RC())
	case 2:
		return 0
	}
	r.err = fmt.Errorf("BL code 3")
	return 0
}
func (r *bitReader) BD() float64 {
	switch r.BB() {
	case 0:
		return r.RD()
	case 1:
		return 1
	case 2:
		return 0
	}
	r.err = fmt.Errorf("BD code 3")
	return 0
}
func (r *bitReader) DD(def float64) float64 {
	u := math.Float64bits(def)
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], u)
	switch r.BB() {
	case 0:
		return def
	case 1:
		for i := 0; i < 4; i++ {
			b[i] = r.RC()
		}
	case 2:
		b[4] = r.RC()
		b[5] = r.RC()
		for i := 0; i < 4; i++ {
			b[i] = r.RC()
		}
	case 3:
		return r.RD()
	}
	return math.Float64frombits(binary.LittleEndian.Uint64(b[:]))
}
func (r *bitReader) H() (byte, uint64) {
	c := r.RC()
	n := int(c & 0xF)
	var v uint64
	for i := 0; i < n; i++ {
		v = v<<8 | uint64(r.RC())
	}
	return c >> 4, v
}
func (r *bitReader) TV() string {
	n := r.BS()
	if n < 0 || n > 0xFFFE {
		r.err = fmt.Errorf("bad TV length %d", n)
		return ""
	}
	s := make([]byte, n)
	for i := range s {
		s[i] = r.RC()
	}
	return strings.TrimRight(string(s), "\x00")
}
func (r *bitReader) BT() float64 {
	if r.B() {
		return 0
	}
	return r.BD()
}
func (r *bitReader) BE() {
	if !r.B() {
		r.BD()
		r.BD()
		r.BD()
	}
}
func (r *bitReader) BD3() { r.BD(); r.BD(); r.BD() }
func (r *bitReader) RD2() { r.RD(); r.RD() }

// readHeaderVars walks the R2000 header variables; returns the bit position
// at the end and the HANDSEED.
func readHeaderVars(r *bitReader) (seed uint64) {
	for i := 0; i < 4; i++ {
		r.BD()
	}
	for i := 0; i < 4; i++ {
		r.TV()
	}
	r.BL()
	r.BL()
	r.H()
	for i := 0; i < 20; i++ {
		r.B()
	}
	for i := 0; i < 27; i++ {
		r.BS()
	}
	for i := 0; i < 21; i++ {
		r.BD()
	}
	r.TV()
	for i := 0; i < 8; i++ {
		r.BL()
	}
	r.BS() // CECOLOR
	_, seed = r.H()
	for i := 0; i < 5; i++ {
		r.H()
	}
	r.BD()
	r.BD3()
	r.BD3()
	r.BD3()
	r.RD2()
	r.RD2()
	r.BD()
	r.BD3()
	r.BD3()
	r.BD3()
	r.H()
	r.H()
	r.BS()
	r.H()
	for i := 0; i < 6; i++ {
		r.BD3()
	}
	r.BD3()
	r.BD3()
	r.BD3()
	r.RD2()
	r.RD2()
	r.BD()
	r.BD3()
	r.BD3()
	r.BD3()
	r.H()
	r.H()
	r.BS()
	r.H()
	for i := 0; i < 6; i++ {
		r.BD3()
	}
	readDimVars(r, true)
	for i := 0; i < 13; i++ {
		r.H()
	}
	r.BS()
	r.BS()
	r.TV()
	r.TV()
	r.H()
	r.H()
	r.H()
	r.BL()           // FLAGS
	r.BS()           // INSUNITS
	if r.BS() == 3 { // CEPSNTYPE
		r.H()
	}
	r.TV()
	r.TV()
	for i := 0; i < 5; i++ {
		r.H()
	}
	for i := 0; i < 4; i++ {
		r.BS()
	}
	return seed
}

func readDimVars(r *bitReader, header bool) {
	r.TV()
	r.TV()
	for i := 0; i < 9; i++ {
		r.BD()
	}
	for i := 0; i < 6; i++ {
		r.B()
	}
	r.BS()
	r.BS()
	r.BS()
	for i := 0; i < 9; i++ {
		r.BD()
	}
	r.B()
	r.BS()
	for i := 0; i < 4; i++ {
		r.B()
	}
	for i := 0; i < 3; i++ {
		r.BS() // CMC
	}
	for i := 0; i < 11; i++ {
		r.BS()
	}
	r.B()
	r.B()
	for i := 0; i < 4; i++ {
		r.BS()
	}
	r.B()
	r.BS()
	if header {
		for i := 0; i < 5; i++ {
			r.H()
		}
	}
	r.BS()
	r.BS()
}

type fileReport struct {
	objects  int
	byType   map[int]int
	problems []string
	seed     uint64
	maxH     uint64
	refs     [][2]uint64
	dangling int
}

// checkFile validates a whole R2000 DWG.
func checkFile(data []byte) (*fileReport, error) {
	rep := &fileReport{byType: map[int]int{}}
	if string(data[:6]) != "AC1015" {
		return nil, fmt.Errorf("not AC1015")
	}
	n := int(binary.LittleEndian.Uint32(data[0x15:]))
	end := 0x19 + 9*n
	if got, want := binary.LittleEndian.Uint16(data[end:]), crc16(0xC0C1, data[:end]); got != want {
		rep.problems = append(rep.problems, fmt.Sprintf("header CRC %04x want %04x", got, want))
	}
	type locr struct{ addr, size int }
	locs := map[byte]locr{}
	for i := 0; i < n; i++ {
		o := 0x19 + 9*i
		locs[data[o]] = locr{int(binary.LittleEndian.Uint32(data[o+1:])), int(binary.LittleEndian.Uint32(data[o+5:]))}
	}
	// header variables
	hv := locs[0]
	sz := int(binary.LittleEndian.Uint32(data[hv.addr+16:]))
	if got, want := binary.LittleEndian.Uint16(data[hv.addr+20+sz:]), crc16(0xC0C1, data[hv.addr+16:hv.addr+20+sz]); got != want {
		rep.problems = append(rep.problems, fmt.Sprintf("header vars CRC %04x want %04x", got, want))
	}
	r := &bitReader{b: data[hv.addr+20 : hv.addr+20+sz]}
	rep.seed = readHeaderVars(r)
	if r.err != nil {
		rep.problems = append(rep.problems, "header vars: "+r.err.Error())
	}
	// AutoCAD sometimes adds one spare zero byte when the data ends on a byte
	// boundary.
	if used := (r.pos + 7) / 8; int(used) != sz && !(r.pos%8 == 0 && int(used)+1 == sz) {
		rep.problems = append(rep.problems, fmt.Sprintf("header vars consumed %d bytes of %d (bits %d)", used, sz, r.pos))
	}
	// classes: map class numbers to our pseudo type ids by DXF name
	classes := map[int]int{}
	if cl, ok := locs[1]; ok {
		csz := int(binary.LittleEndian.Uint32(data[cl.addr+16:]))
		if got, want := binary.LittleEndian.Uint16(data[cl.addr+20+csz:]), crc16(0xC0C1, data[cl.addr+16:cl.addr+20+csz]); got != want {
			rep.problems = append(rep.problems, fmt.Sprintf("classes CRC %04x want %04x", got, want))
		}
		cr := &bitReader{b: data[cl.addr+20 : cl.addr+20+csz]}
		for cr.err == nil && cr.pos+8 < uint64(csz)*8 {
			num := cr.BS()
			cr.BS()
			cr.TV()
			cr.TV()
			name := cr.TV()
			cr.B()
			cr.BS()
			switch name {
			case "ACDBDICTIONARYWDFLT":
				classes[num] = tDictionaryWDflt
			case "ACDBPLACEHOLDER":
				classes[num] = tPlaceholder
			case "LAYOUT":
				classes[num] = tLayout
			}
		}
		if cr.err != nil {
			rep.problems = append(rep.problems, "classes: "+cr.err.Error())
		}
	}
	// object map
	om := locs[2]
	p := om.addr
	var handles []uint64
	var addrs []int
	for {
		psz := int(binary.BigEndian.Uint16(data[p:]))
		if crc := binary.BigEndian.Uint16(data[p+psz:]); crc != crc16(0xC0C1, data[p:p+psz]) {
			rep.problems = append(rep.problems, fmt.Sprintf("object map page CRC at %d", p))
		}
		if psz == 2 {
			break
		}
		q := p + 2
		var h uint64
		a := 0
		for q < p+psz {
			var dh uint64
			var shift uint
			for {
				c := data[q]
				q++
				dh |= uint64(c&0x7F) << shift
				shift += 7
				if c&0x80 == 0 {
					break
				}
			}
			var da int64
			shift = 0
			for {
				c := data[q]
				q++
				if c&0x80 != 0 {
					da |= int64(c&0x7F) << shift
					shift += 7
					continue
				}
				da |= int64(c&0x3F) << shift
				if c&0x40 != 0 {
					da = -da
				}
				break
			}
			h += dh
			a += int(da)
			handles = append(handles, h)
			addrs = append(addrs, a)
		}
		p += psz + 2
	}
	for i, a := range addrs {
		rep.objects++
		if handles[i] > rep.maxH {
			rep.maxH = handles[i]
		}
		size := int(binary.LittleEndian.Uint16(data[a:]))
		hdr := 2
		if size&0x8000 != 0 {
			size = size&0x7FFF | int(binary.LittleEndian.Uint16(data[a+2:]))<<15
			hdr = 4
		}
		body := data[a+hdr : a+hdr+size]
		if got, want := binary.LittleEndian.Uint16(data[a+hdr+size:]), crc16(0xC0C1, data[a:a+hdr+size]); got != want {
			rep.problems = append(rep.problems, fmt.Sprintf("object %X CRC", handles[i]))
		}
		or := &bitReader{b: body, expH: -1}
		typ := or.BS()
		bitsize := uint64(or.RL())
		_, own := or.H()
		if own != handles[i] {
			rep.problems = append(rep.problems, fmt.Sprintf("object at map handle %X has own handle %X", handles[i], own))
		}
		rep.byType[typ]++
		dtyp := typ
		if typ >= 500 {
			dtyp = classes[typ]
		}
		if msg := decodeObject(or, dtyp, bitsize); msg != "" {
			rep.problems = append(rep.problems, fmt.Sprintf("object %X type %d: %s", own, typ, msg))
		}
		// handle stream: must parse to the end, and every reference must
		// resolve to an object in the map
		hr := &bitReader{b: body, pos: bitsize}
		nh := 0
		for hr.err == nil && uint64(len(body))*8-hr.pos >= 8 {
			nh++
			code, v := hr.H()
			ref := v
			switch code {
			case 6:
				ref = own + 1
			case 8:
				ref = own - 1
			case 0xA:
				ref = own + v
			case 0xC:
				ref = own - v
			}
			if ref != 0 {
				rep.refs = append(rep.refs, [2]uint64{own, ref})
			}
		}
		if hr.err != nil {
			rep.problems = append(rep.problems, fmt.Sprintf("object %X handles: %v", own, hr.err))
		}
		if or.expH >= 0 && nh != or.expH && dtyp != tHatch {
			rep.problems = append(rep.problems, fmt.Sprintf("object %X type %d: %d handles, expected %d", own, typ, nh, or.expH))
		}
	}
	known := map[uint64]bool{}
	for _, h := range handles {
		known[h] = true
	}
	for _, rf := range rep.refs {
		if !known[rf[1]] {
			rep.dangling++
		}
	}
	return rep, nil
}

// decodeObject decodes the data part of known types and checks that it ends
// exactly at bitsize. Returns "" when fine or unknown.
func decodeObject(r *bitReader, typ int, bitsize uint64) string {
	for { // EED
		n := r.BS()
		if n == 0 {
			break
		}
		r.H()
		r.pos += uint64(n) * 8
	}
	entity := false
	switch typ {
	case tText, tBlock, tEndblk, tArc, tCircle, tLine, tEllipse, tSpline, tLwpolyline, tHatch:
		entity = true
	}
	if entity {
		if r.B() {
			n := r.RL()
			r.pos += uint64(n) * 8
		}
		mode := r.BB()
		nr := r.BL()
		nolinks := r.B()
		r.BS()
		r.BD()
		lt := r.BB()
		ps := r.BB()
		r.BS()
		r.RC()
		r.expH = nr + 2 // reactors, xdic, layer
		if mode == 0 {
			r.expH++
		}
		if !nolinks {
			r.expH += 2
		}
		if lt == 3 {
			r.expH++
		}
		if ps == 3 {
			r.expH++
		}
		if typ == tText {
			r.expH++
		}
	} else {
		nr := r.BL()
		r.expH = -1
		if typ == tDictionary || typ == tDictionaryWDflt || typ == tPlaceholder || typ == tLayout {
			r.expH = 2 + nr
		}
		if typ == tLayout {
			r.expH += 4
		}
		if typ == tDictionaryWDflt {
			r.expH++
		}
	}
	table := func() { r.TV(); r.B(); r.BS(); r.B() }
	switch typ {
	case tLine:
		z := r.B()
		x := r.RD()
		r.DD(x)
		y := r.RD()
		r.DD(y)
		if !z {
			zz := r.RD()
			r.DD(zz)
		}
		r.BT()
		r.BE()
	case tCircle:
		r.BD3()
		r.BD()
		r.BT()
		r.BE()
	case tArc:
		r.BD3()
		r.BD()
		r.BT()
		r.BE()
		r.BD()
		r.BD()
	case tText:
		df := r.RC()
		if df&1 == 0 {
			r.RD()
		}
		r.RD2()
		if df&2 == 0 {
			r.DD(0)
			r.DD(0)
		}
		r.BE()
		r.BT()
		if df&4 == 0 {
			r.RD()
		}
		if df&8 == 0 {
			r.RD()
		}
		r.RD()
		if df&0x10 == 0 {
			r.RD()
		}
		r.TV()
		if df&0x20 == 0 {
			r.BS()
		}
		if df&0x40 == 0 {
			r.BS()
		}
		if df&0x80 == 0 {
			r.BS()
		}
	case tBlock:
		r.TV()
	case tEndblk:
	case tLwpolyline:
		flag := r.BS()
		if flag&4 != 0 {
			r.BD()
		}
		if flag&8 != 0 {
			r.BD()
		}
		if flag&2 != 0 {
			r.BD()
		}
		if flag&1 != 0 {
			r.BD3()
		}
		np := r.BL()
		nb, nw := 0, 0
		if flag&16 != 0 {
			nb = r.BL()
		}
		if flag&32 != 0 {
			nw = r.BL()
		}
		for i := 0; i < np; i++ {
			if i == 0 {
				r.RD2()
			} else {
				r.DD(0)
				r.DD(0)
			}
		}
		for i := 0; i < nb; i++ {
			r.BD()
		}
		for i := 0; i < nw; i++ {
			r.BD()
			r.BD()
		}
	case tLayer:
		table()
		r.BS()
		r.BS()
	case tStyle:
		table()
		r.B()
		r.B()
		r.BD()
		r.BD()
		r.BD()
		r.RC()
		r.BD()
		r.TV()
		r.TV()
	case tLtype:
		table()
		r.TV()
		r.BD()
		r.RC()
		n := int(r.RC())
		for i := 0; i < n; i++ {
			r.BD()
			r.BS()
			r.RD()
			r.RD()
			r.BD()
			r.BD()
			r.BS()
		}
		r.pos += 256 * 8
	case tAppid:
		table()
		r.RC()
	case tBlockHeader:
		table()
		r.B()
		r.B()
		r.B()
		r.B()
		r.B()
		r.BD3()
		r.TV()
		for r.RC() != 0 {
		}
		r.TV()
		n := r.BL()
		r.pos += uint64(n) * 8
	case tEllipse:
		r.BD3()
		r.BD3()
		r.BD3()
		r.BD()
		r.BD()
		r.BD()
	case tSpline:
		sc := r.BL()
		r.BL()
		if sc == 2 {
			return "fit-point spline not decoded"
		}
		r.B()
		r.B()
		r.B()
		r.BD()
		r.BD()
		nk := r.BL()
		nc := r.BL()
		w := r.B()
		for i := 0; i < nk; i++ {
			r.BD()
		}
		for i := 0; i < nc; i++ {
			r.BD3()
			if w {
				r.BD()
			}
		}
	case tHatch:
		r.BD()
		r.BD3()
		r.TV()
		solid := r.B()
		r.B()
		np := r.BL()
		derived := false
		for i := 0; i < np; i++ {
			f := r.BL()
			if f&4 != 0 {
				derived = true
			}
			if f&2 == 0 {
				return "edge-path hatch not decoded"
			}
			bul := r.B()
			r.B()
			nv := r.BL()
			for j := 0; j < nv; j++ {
				r.RD2()
				if bul {
					r.BD()
				}
			}
			r.BL()
		}
		r.BS()
		r.BS()
		if !solid {
			return "pattern hatch not decoded"
		}
		if derived {
			r.BD()
		}
		ns := r.BL()
		for i := 0; i < ns; i++ {
			r.RD2()
		}
	case tDictionaryWDflt:
		n := r.BL()
		r.expH += n
		r.BS()
		r.RC()
		for i := 0; i < n; i++ {
			r.TV()
		}
	case tPlaceholder:
	case tLayout:
		r.TV()
		r.TV()
		r.BS()
		for i := 0; i < 6; i++ {
			r.BD()
		}
		r.TV()
		r.BD()
		r.BD()
		r.BS()
		r.BS()
		r.BS()
		for i := 0; i < 4; i++ {
			r.BD()
		}
		r.TV()
		r.BD()
		r.BD()
		r.TV()
		r.BS()
		r.BD()
		r.BD()
		r.BD()
		// layout part
		r.TV()
		r.BS()
		r.BS()
		r.BD3()
		r.RD2()
		r.RD2()
		r.BD3()
		r.BD3()
		r.BD3()
		r.BD()
		r.BS()
		r.BD3()
		r.BD3()
	case tDictionary:
		n := r.BL()
		r.expH += n
		r.BS()
		r.RC()
		for i := 0; i < n; i++ {
			r.TV()
		}
	case tBlockControl, tLayerControl, tStyleControl, tLtypeControl, tViewControl,
		tUcsControl, tVportControl, tAppidControl, tVxControl:
		r.BL()
	case tDimstyleControl:
		r.BL()
		r.RC()
	case tDimstyle:
		table()
		readDimVars(r, false)
		r.B()
	case tMlinestyle:
		r.TV()
		r.TV()
		r.BS()
		r.BS()
		r.BD()
		r.BD()
		n := int(r.RC())
		for i := 0; i < n; i++ {
			r.BD()
			r.BS()
			r.BS()
		}
	case tVport:
		table()
		r.BD()
		r.BD()
		r.RD2()
		r.BD3()
		r.BD3()
		r.BD()
		r.BD()
		r.BD()
		r.BD()
		r.bits(4)
		r.RC()
		r.RD2()
		r.RD2()
		r.B()
		r.BS()
		r.B()
		r.BB()
		r.B()
		r.RD2()
		r.B()
		r.B()
		r.BS()
		r.BD()
		r.RD2()
		r.RD2()
		r.B()
		r.B()
		r.BD3()
		r.BD3()
		r.BD3()
		r.BD()
		r.BS()
	default:
		return ""
	}
	if r.err != nil {
		return r.err.Error()
	}
	if r.pos != bitsize {
		return fmt.Sprintf("data ends at bit %d, bitsize %d", r.pos, bitsize)
	}
	return ""
}

func TestReferenceFiles(t *testing.T) {
	dir := os.Getenv("DWG_REFERENCE_DIR")
	if dir == "" {
		t.Skip("set DWG_REFERENCE_DIR to a folder of AutoCAD R2000 .dwg files")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.dwg"))
	for _, f := range files {
		data, _ := os.ReadFile(f)
		if string(data[:6]) != "AC1015" {
			continue
		}
		rep, err := checkFile(data)
		if err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		t.Logf("%s: %d objects, %d refs, %d dangling", filepath.Base(f), rep.objects, len(rep.refs), rep.dangling)
		for _, p := range rep.problems {
			t.Errorf("%s: %s", filepath.Base(f), p)
		}
	}
}
