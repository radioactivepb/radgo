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

	"git.radon.win/radon/radlib-go/v2/cad/drawing"
)

// testChecks are the strict reader's checks of the tables and the model
// space record.
var testChecks = &strictChecks{
	file: func(f *rdFile, d *drawing.Drawing) error {
		// §22: template data holds MEASUREMENT, 1 for millimetres.
		r := f.recs[4]
		tp := f.b[r[0] : r[0]+r[1]]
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
		if flags&1 != 0 || flags&8 != 0 {
			return fmt.Errorf("layer %q flags %#x", name, flags)
		}
		// The writer puts the placeholder right after the plot style
		// dictionary.
		if ps != f.hv("DICT_PLOTSTYLES")+1 {
			return fmt.Errorf("layer %q plot style %X", name, ps)
		}
		if lt != f.hv("LT_CONTINUOUS") {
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

// readDWG parses a whole R2000 file with the strict reader.
func readDWG(b []byte) (*rdFile, error) {
	lim := ReadOptions{MaxFileSize: math.MaxInt64, MaxObjects: math.MaxInt32, MaxEntities: math.MaxInt32, MaxVertices: math.MaxInt32}
	f, err := parseFile(b, lim, true)
	if err != nil {
		return nil, err
	}
	f.chk = testChecks
	f.work = math.MaxInt64

	for i := 0; i < 5; i++ {
		if _, ok := f.recs[i]; !ok {
			return nil, fmt.Errorf("no locator %d", i)
		}
	}
	// §25: unknown section.
	r := f.recs[3]
	unk := b[r[0] : r[0]+r[1]]
	if len(unk) != 53 || le32(unk) != 0 || int(le32(unk[4:])) != len(f.omap)+3 {
		return nil, fmt.Errorf("unknown section % x", unk)
	}
	objStart := int(le32(unk[16:]))

	// §14.2: preview area.
	if at := f.imageAt; at != 0 {
		if at+37 > len(b) || !bytes.Equal(b[at:at+16], sentImageStart[:]) ||
			b[at+20] != 0 || !bytes.Equal(b[at+21:at+37], sentImageEnd[:]) {
			return nil, fmt.Errorf("preview area")
		}
	}

	// §20: every object in the map.
	f.objs = map[uint64]objInfo{}
	minAt := len(b)
	for h, at := range f.omap {
		o, err := f.readObject(at)
		if err != nil {
			return nil, fmt.Errorf("object %X at %#x: %w", h, at, err)
		}
		if o.handle != h {
			return nil, fmt.Errorf("object at %#x has handle %X, map says %X", at, o.handle, h)
		}
		f.objs[h] = objInfo{typ: o.typ, at: at, owner: o.owner, entity: o.entity}
		minAt = min(minAt, at)
	}
	if len(f.omap) > 0 && minAt != objStart {
		return nil, fmt.Errorf("objects start at %#x, unknown section says %#x", minAt, objStart)
	}
	seed := f.hv("HANDSEED")
	for h := range f.objs {
		if h >= seed {
			return nil, fmt.Errorf("handle %X not below HANDSEED %X", h, seed)
		}
	}
	return f, nil
}
