package dwg

// The strict test reader: Read's decoder (read.go) with every check of a
// value Write fixes turned on, plus a first pass that decodes every
// object in the object map, and checks of the sections Read does not
// need (unknown section, template, preview area). verify_test.go then
// decodes every object by its type.

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"slices"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// testChecks are the strict reader's checks of the tables and the model
// space record.
var testChecks = &strictChecks{
	file: func(f *rdFile, d *drawing.Drawing) error {
		// §22: template data holds MEASUREMENT, 1 for millimetres.
		tp := f.template
		if len(tp) != 4 || tp[0] != 0 || tp[1] != 0 {
			return fmt.Errorf("template % x", tp)
		}
		measure := int(binary.LittleEndian.Uint16(tp[2:]))
		switch u := f.hdr["INSUNITS"].(int); {
		case u != 0 && u != 1 && u != 4:
			return fmt.Errorf("INSUNITS %d", u)
		case (d.Units == drawing.Millimeters) != (measure == 1):
			return fmt.Errorf("MEASUREMENT %d for units %v", measure, d.Units)
		}
		return nil
	},
	layer: func(f *rdFile, name string, flags int, ps, lt uint64) error {
		if c := flags >> 5; flags&4 != 0 || c < 0 || c > lwCodeDefault || c > 23 && c < lwCodeDefault {
			return fmt.Errorf("layer %q flags %#x", name, flags)
		}
		// The writer puts the placeholder right after the plot style
		// dictionary.
		if ps != f.hv("DICT_PLOTSTYLES")+1 {
			return fmt.Errorf("layer %q plot style %X", name, ps)
		}
		if f.objs[lt].typ != typeLtype || lt == f.hv("LT_BYLAYER") || lt == f.hv("LT_BYBLOCK") {
			return fmt.Errorf("layer %q linetype %X", name, lt)
		}
		return nil
	},
	modelSpace: func(f *rdFile, name string, blk, endblk, layout uint64) error {
		if name != "*Model_Space" {
			return fmt.Errorf("model space record %q", name)
		}
		for _, h := range []uint64{blk, endblk} {
			o, err := f.obj(h, -1)
			if err != nil {
				return err
			}
			if o.mode != 2 {
				return fmt.Errorf("BLOCK/ENDBLK mode %d", o.mode)
			}
			if o.typ == typeBlock {
				if s := o.main.text(); s != "*Model_Space" {
					return fmt.Errorf("BLOCK name %q", s)
				}
			}
			if err := o.done(); err != nil {
				return err
			}
		}
		if lo, err := f.obj(layout, -1); err != nil || f.classes[lo.typ].dxf != "LAYOUT" {
			return fmt.Errorf("model space layout %X: %v", layout, err)
		}
		return nil
	},
}

// readDWG parses a whole file with the strict reader.
func readDWG(b []byte) (*rdFile, error) {
	lim := ReadOptions{MaxFileSize: math.MaxInt64, MaxObjects: math.MaxInt32, MaxEntities: math.MaxInt32, MaxVertices: math.MaxInt32}
	f, err := parseFile(b, lim, true)
	if err != nil {
		return nil, err
	}
	f.chk = testChecks
	f.work = math.MaxInt64

	if f.ver >= R2004 {
		if err := f.strictSections(b); err != nil {
			return nil, err
		}
		return f, f.allObjects(4)
	}
	for i := 0; i < 5; i++ {
		if _, ok := f.recs[i]; !ok {
			return nil, fmt.Errorf("no locator %d", i)
		}
	}
	// §25: the unknown section, which AutoCAD leaves empty too.
	if r := f.recs[3]; r != [2]int{} {
		return nil, fmt.Errorf("unknown section at %v", r)
	}
	f.template = b[f.recs[4][0] : f.recs[4][0]+f.recs[4][1]]

	// §14.2: preview area.
	if at := f.imageAt; at != 0 {
		if at+37 > len(b) || !emptyPreview(b[at:at+37]) {
			return nil, fmt.Errorf("preview area")
		}
	}
	// The objects follow the classes and one long.
	return f, f.allObjects(f.recs[1][0] + f.recs[1][1] + 4)
}

// emptyPreview says whether p is a preview area without an image.
func emptyPreview(p []byte) bool {
	return len(p) == 37 && bytes.Equal(p[:16], sentImageStart[:]) && le32(p[16:]) == 1 &&
		p[20] == 0 && bytes.Equal(p[21:], sentImageEnd[:])
}

// allObjects decodes every object in the map (§20). The first one starts
// at objStart.
func (f *rdFile) allObjects(objStart int) error {
	f.objs = map[uint64]objInfo{}
	minAt := len(f.b)
	for h, at := range f.omap {
		o, err := f.readObject(at)
		if err != nil {
			return fmt.Errorf("object %X at %#x: %w", h, at, err)
		}
		if o.handle != h {
			return fmt.Errorf("object at %#x has handle %X, map says %X", at, o.handle, h)
		}
		f.objs[h] = objInfo{typ: o.typ, at: at, owner: o.owner, entity: o.entity}
		minAt = min(minAt, at)
	}
	if len(f.omap) > 0 && minAt != objStart {
		return fmt.Errorf("objects start at %#x, expected %#x", minAt, objStart)
	}
	seed := f.hv("HANDSEED")
	for h := range f.objs {
		if h >= seed {
			return fmt.Errorf("handle %X not below HANDSEED %X", h, seed)
		}
	}
	return nil
}

// strictSections checks the container of an R2004 file and the sections
// that Read does not need. b is the file.
func (f *rdFile) strictSections(b []byte) error {
	want := []string{secEmpty, secFileDepList, secPreview, secSummaryInfo, secRevHistory, secObjects,
		secFreeSpace, secTemplate, secHandles, secClasses, secAuxHeader, secHeader}
	if !slices.Equal(f.con.order, want) {
		return fmt.Errorf("sections %q", f.con.order)
	}
	at := map[string]int{} // the file offset of the first page
	secs := map[string][]byte{}
	for _, p := range f.con.pages { // those of the objects are read already
		h := bytes.Clone(b[p[0] : p[0]+dataHeaderSize])
		maskPageHeader(h, p[0])
		for name, s := range f.con.secs {
			if le32(h) == typeDataPage && le32(h[4:]) == s.id && le32(h[0x10:]) == 0 {
				at[name] = p[0]
			}
		}
	}
	for _, name := range []string{secEmpty, secFileDepList, secPreview, secSummaryInfo, secRevHistory, secFreeSpace, secTemplate, secAuxHeader} {
		s, err := f.con.section(name)
		if err != nil {
			return err
		}
		secs[name] = s
	}
	if len(f.con.pages) != 2 { // the two maps
		return fmt.Errorf("pages that no section has: %v", f.con.pages)
	}
	f.template = secs[secTemplate]
	if f.con.preview != at[secPreview]+dataHeaderSize || f.con.summary != at[secSummaryInfo]+dataHeaderSize {
		return fmt.Errorf("addresses %#x, %#x of preview and summary", f.con.preview, f.con.summary)
	}
	if !emptyPreview(secs[secPreview]) {
		return fmt.Errorf("preview % x", secs[secPreview])
	}
	if n := len(secs[secEmpty]); n != 0 {
		return fmt.Errorf("empty section of %d bytes", n)
	}
	for name, n := range map[string]int{secFileDepList: 8, secRevHistory: 12} {
		if s := secs[name]; !bytes.Equal(s, make([]byte, n)) {
			return fmt.Errorf("%s % x", name, s)
		}
	}
	// §21.1: the count of objects, and where they are in the file.
	fs := secs[secFreeSpace]
	if len(fs) != 53 || int(le32(fs[4:])) != len(f.omap) || fs[20] != 4 {
		return fmt.Errorf("free space % x", fs)
	}
	objectsAt := int(le32(fs[freeSpaceObjectsAt:]))
	h := bytes.Clone(b[objectsAt : objectsAt+dataHeaderSize])
	maskPageHeader(h, objectsAt)
	if le32(h) != typeDataPage || le32(h[4:]) != f.con.secs[secObjects].id || le32(h[0x10:]) != 0 {
		return fmt.Errorf("no first page of the objects at %#x", objectsAt)
	}
	// §27: the auxiliary header, with HANDSEED.
	if a := secs[secAuxHeader]; len(a) != 123 || !bytes.Equal(a[:3], []byte{0xFF, 0x77, 1}) || uint64(le32(a[79:])) != f.hv("HANDSEED") {
		return fmt.Errorf("auxiliary header % x", a)
	}
	// §13: eight empty strings, three times and no properties.
	si := secs[secSummaryInfo]
	for i := 0; i < 8; i++ {
		if len(si) < 3 || si[0] != 1 || si[1] != 0 || si[2] != 0 {
			return fmt.Errorf("summary string % x", si)
		}
		si = si[3:]
	}
	if len(si) != 8+8+8+2+8 || !bytes.Equal(si[8:16], si[16:24]) {
		return fmt.Errorf("summary % x", si)
	}
	// §20: the objects follow one long.
	if le32(f.b) != 0x0DCA {
		return fmt.Errorf("objects start with % x", f.b[:4])
	}
	return nil
}
