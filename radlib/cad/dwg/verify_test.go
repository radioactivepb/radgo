package dwg

import (
	"fmt"
	"sort"
	"strings"
)

// verifyAll decodes every object in the file by its type, following the
// ODA spec prescriptions (§20.4), checks that each object's fields end
// exactly at its RL end bit and its handles at its last byte, and that
// every handle reference points at an object in the file. It must run
// after toDrawing, which decodes the entities and tables it skips.
func (f *rdFile) verifyAll() error {
	hs := make([]uint64, 0, len(f.objs))
	for h := range f.objs {
		hs = append(hs, h)
	}
	sort.Slice(hs, func(i, j int) bool { return hs[i] < hs[j] })
	for _, h := range hs {
		o, err := f.obj(h, -1)
		if err != nil {
			return err
		}
		if err := f.verifyObject(o); err != nil {
			return fmt.Errorf("object %X type %#x: %w", h, o.typ, err)
		}
	}
	for _, r := range f.refs {
		if r.h != 0 {
			if _, ok := f.objs[r.h]; !ok {
				return fmt.Errorf("dangling handle reference %X (code %d)", r.h, r.code)
			}
		}
	}
	return nil
}

func (f *rdFile) verifyObject(o *rdObj) error {
	m := o.main
	r2004, wide := f.ver >= R2004, f.ver >= r2007
	ctrl := func(extra int) {
		n := int(m.bl())
		if n < 0 || n > m.left()+o.hs.left() {
			m.fail(fmt.Errorf("control count %d", n))
			return
		}
		for i := 0; i < n; i++ {
			e := o.ref(2)
			if eo, ok := f.objs[e.h]; ok {
				if eo.owner != o.handle {
					m.fail(fmt.Errorf("entry %X owned by %X", e.h, eo.owner))
				}
			}
		}
		for i := 0; i < extra; i++ {
			o.ref(3)
		}
	}
	entry := func() {
		m.text()
		m.bit()
		if !wide {
			m.bs()
		}
		m.bit()
	}
	typ := o.typ
	if f.exact && typ >= 500 { // a class of another file
		switch f.classes[typ].dxf {
		case "ACDBDICTIONARYWDFLT":
			typ = 500 + classDictWdflt
		case "ACDBPLACEHOLDER":
			typ = 500 + classPlaceholder
		case "LAYOUT":
			typ = 500 + classLayout
		default:
			return nil
		}
	}
	switch typ {
	case typeBlockControl, typeLtypeControl:
		ctrl(2)
	case typeLayerControl, typeStyleControl, typeViewControl, typeUCSControl,
		typeVportControl, typeAppidControl, typeVpEntCtl:
		ctrl(0)
	case typeDimstyleCtl:
		ctrl(0)
		x := m.rc()
		if f.exact && wide { // a count of handles more
			for ; x > 0; x-- {
				o.ref(5)
			}
		}
		if x != 0 {
			return fmt.Errorf("DIMSTYLE control byte %d", x)
		}
	case typeLayer, typeStyle, typeLtype:
		return nil // decoded by toDrawing
	case typeBlockHeader:
		entry()
		m.bit()
		m.bit()
		xref := m.bit()
		xref = m.bit() || xref // an overlaid one
		m.bit()
		owned := 0
		if r2004 && !xref { // PROVENANCE.md, "Drawings of AutoCAD 2007 and later"
			owned = int(m.bl())
		}
		m.bd3r()
		m.text()
		inserts := 0
		for m.rc() != 0 && m.err == nil {
			inserts++
		}
		m.text()
		m.skip(int(m.bl()))
		if wide {
			// Units, explodable, scaling: as AutoCAD has them for the spaces.
			if u, e, c := m.bs(), m.bit(), m.rc(); !f.exact && (u != 0 || !e || c != 0) {
				return fmt.Errorf("block units %d, explodable %v, scaling %d", u, e, c)
			}
		}
		o.ref(5)
		blk := o.ref(3).h
		if r2004 {
			for i := 0; i < owned; i++ {
				if h := o.ref(3).h; !f.objs[h].entity {
					return fmt.Errorf("owned object %X is no entity", h)
				}
			}
		} else {
			o.ref(4)
			o.ref(4)
		}
		end := o.ref(3).h
		for i := 0; i < inserts; i++ {
			o.ref(4)
		}
		o.ref(5)
		for _, h := range []uint64{blk, end} {
			if b, ok := f.objs[h]; !ok || (b.typ != typeBlock && b.typ != typeEndblk) {
				return fmt.Errorf("BLOCK/ENDBLK %X", h)
			}
		}
	case typeViewport:
		_, _, err := f.viewport(o)
		return err
	case typeVpEntHdr:
		entry()
		m.bit()
		o.ref(5)
		o.ref(4)
		o.ref(5)
	case typeBlock:
		m.text()
	case typeEndblk, typeSeqend, typeVertex2D:
		if o.typ == typeVertex2D {
			return nil // decoded with its polyline
		}
	case typeVport:
		entry()
		for i := 0; i < 2; i++ {
			m.bd()
		}
		m.rd()
		m.rd()
		m.bd3r()
		m.bd3r()
		for i := 0; i < 4; i++ {
			m.bd() // twist, lens, front and back clip
		}
		m.bits(4)
		m.rc()
		if wide { // lights
			on, kind, bright, contrast, c := m.bit(), m.rc(), m.bd(), m.bd(), m.cmc(f.ver)
			if !f.exact && (!on || kind != 1 || bright != 0 || contrast != 0 || c.index != 250) {
				return fmt.Errorf("lights %v %d %v %v %+v", on, kind, bright, contrast, c)
			}
		}
		for i := 0; i < 4; i++ {
			m.rd()
		}
		m.bit()
		m.bs()
		m.bit()
		m.bits(2)
		m.bit()
		m.rd()
		m.rd()
		m.bit()
		m.bit()
		m.bs()
		m.bd()
		for i := 0; i < 4; i++ {
			m.rd()
		}
		m.bit()
		m.bit()
		m.bd3r()
		m.bd3r()
		m.bd3r()
		m.bd()
		m.bs()
		if wide {
			// Grid flags and major grid lines, as in AutoCAD's files.
			if a, b := m.bs(), m.bs(); !f.exact && (a != 3 || b != 5) {
				return fmt.Errorf("grid flags %d, major lines %d", a, b)
			}
		}
		o.ref(5) // external reference block
		if wide {
			o.ref(4) // background
			if h := o.ref(5).h; !(f.exact && h == 0) && f.classes[f.objs[h].typ].dxf != "VISUALSTYLE" {
				return fmt.Errorf("visual style %X", h)
			}
			if h := o.ref(3).h; !f.exact && h != 0 {
				return fmt.Errorf("sun %X", h)
			}
		}
		o.ref(5) // UCSs
		o.ref(5)
	case typeAppid:
		entry()
		m.rc()
		o.ref(5)
	case typeDimstyle:
		entry()
		m.text()
		m.text()
		for i := 0; i < 9; i++ {
			m.bd()
		}
		if wide {
			m.bd()
			m.bd()
			m.bs()
			m.cmc(f.ver)
		}
		for i := 0; i < 6; i++ {
			m.bit()
		}
		for i := 0; i < 3; i++ {
			m.bs()
		}
		if wide {
			m.bs()
		}
		for i := 0; i < 9; i++ {
			m.bd()
		}
		m.bit()
		m.bs()
		for i := 0; i < 4; i++ {
			m.bit()
		}
		for i := 0; i < 3; i++ {
			m.cmc(f.ver) // DIMCLRD, DIMCLRE, DIMCLRT
		}
		for i := 0; i < 11; i++ {
			m.bs() // DIMADEC .. DIMJUST
		}
		m.bit()
		m.bit()
		for i := 0; i < 4; i++ {
			m.bs()
		}
		m.bit()
		m.bs()
		if wide {
			m.bit()
		}
		if f.ver >= r2010 {
			m.bit()
			m.bd()
			m.text()
			m.bd()
			m.text()
		}
		m.bs()
		m.bs()
		m.bit()
		for i := 0; i < 6; i++ {
			o.ref(5)
		}
		if wide {
			for i := 0; i < 3; i++ {
				o.ref(5)
			}
		}
	case typeDictionary, 500 + classDictWdflt:
		if typ != typeDictionary && f.classes[o.typ].dxf != "ACDBDICTIONARYWDFLT" {
			return fmt.Errorf("class %q", f.classes[o.typ].dxf)
		}
		n := int(m.bl())
		if n < 0 || n > m.left() {
			return fmt.Errorf("dictionary count %d", n)
		}
		m.bs()
		m.rc()
		last := ""
		for i := 0; i < n; i++ {
			// AutoCAD sorts them so, in every file of R2007 and later seen.
			s := strings.ToLower(m.text())
			if wide && m.err == nil && s < last {
				return fmt.Errorf("dictionary entry %q after %q", s, last)
			}
			last = s
		}
		for i := 0; i < n; i++ {
			o.ref(2)
		}
		if o.typ != typeDictionary {
			o.ref(5)
		}
	case typePlaceholder, 500 + classPlaceholder:
		if o.typ >= 500 && f.classes[o.typ].dxf != "ACDBPLACEHOLDER" {
			return fmt.Errorf("class %q", f.classes[o.typ].dxf)
		}
	case typeMlinestyle:
		m.text()
		m.text()
		m.bs()
		m.cmc(f.ver) // fill
		m.bd()
		m.bd()
		n := int(m.rc())
		for i := 0; i < n; i++ {
			m.bd()
			m.cmc(f.ver)
			if f.ver >= r2018 {
				o.ref(5)
			} else {
				m.bs()
			}
		}
	case typeLayout, 500 + classLayout:
		if !f.isLayout(o.typ) {
			return fmt.Errorf("class %q", f.classes[o.typ].dxf)
		}
		m.text()
		m.text()
		m.bs()
		for i := 0; i < 6; i++ {
			m.bd()
		}
		m.text()
		m.bd()
		m.bd()
		m.bs()
		m.bs()
		m.bs()
		for i := 0; i < 4; i++ {
			m.bd()
		}
		if !r2004 {
			m.text()
		}
		m.bd()
		m.bd()
		m.text()
		m.bs()
		m.bd()
		m.bd()
		m.bd()
		if r2004 {
			m.bs()
			m.bs()
			m.bs()
		}
		m.text()
		tab := m.bl()
		if flags := m.bs(); f.strict && (flags == 1) != (tab == 0) { // Write has PSLTSCALE 0 on sheets; AutoCAD's own files have either
			return fmt.Errorf("tab %d has layout flags %d", tab, flags)
		}
		m.bd3r()
		for i := 0; i < 4; i++ {
			m.rd()
		}
		m.bd3r()
		m.bd3r()
		m.bd3r()
		m.bd()
		m.bs()
		m.bd3r()
		m.bd3r()
		viewports := 0
		if r2004 {
			viewports = int(m.bl())
			o.ref(5) // plot view
		}
		if wide {
			o.ref(4) // visual style
		}
		br := o.ref(4)
		if b, ok := f.objs[br.h]; !ok || b.typ != typeBlockHeader {
			return fmt.Errorf("layout block record %X", br.h)
		}
		o.ref(4)
		o.ref(5)
		o.ref(5)
		for i := 0; i < viewports; i++ {
			if h := o.ref(4).h; f.objs[h].typ != typeViewport {
				return fmt.Errorf("layout viewport %X", h)
			}
		}
	default:
		if o.entity {
			return nil // model space entities are decoded by toDrawing
		}
		if f.exact {
			return nil
		}
		switch f.classes[typ].dxf {
		case "MATERIAL":
			if err := o.material(); err != nil {
				return err
			}
		case "VISUALSTYLE":
			if err := o.visualStyle(); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unexpected object type")
		}
		if f.objs[o.owner].typ != typeDictionary {
			return fmt.Errorf("owner %X", o.owner)
		}
	}
	return o.done()
}
