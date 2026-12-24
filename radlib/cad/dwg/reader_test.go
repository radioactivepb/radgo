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

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// testChecks are the strict reader's checks of the tables and the model
// space record.
var testChecks = &strictChecks{
	file: func(f *rdFile, d *drawing.Drawing) error {
		// §22: template data holds MEASUREMENT, 1 for millimetres.
		tp := f.template
		// Before it an empty description, from R2007 on with the zero that
		// ends it (observed).
		start := []byte{0, 0}
		if f.ver >= r2007 {
			start = []byte{1, 0, 0, 0}
		}
		if len(tp) != len(start)+2 || !bytes.HasPrefix(tp, start) {
			return fmt.Errorf("template % x", tp)
		}
		measure := int(binary.LittleEndian.Uint16(tp[len(start):]))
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
		if lo, err := f.obj(layout, -1); err != nil || !f.isLayout(lo.typ) {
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
		check := checkContainer
		if f.ver == r2007 {
			check = checkContainer2007
		}
		secs, err := check(b, f.ver)
		if err != nil {
			return nil, err
		}
		f.template = secs["AcDb:Template"]
		if err := f.allObjects(4); err != nil {
			return f, err
		}
		if err := f.checkSections(secs); err != nil || f.ver >= r2007 {
			return f, err
		}
		return f, f.checkR2004Vars(secs)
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
		if f.ver >= R2004 && f.ver < r2007 {
			if err := o.checkR2004(); err != nil {
				return fmt.Errorf("object %X of type %#x: %w", h, o.typ, err)
			}
		}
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
