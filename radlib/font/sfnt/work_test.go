package sfnt

import (
	"encoding/binary"
	"testing"
)

// Work counts what a glyph took, and also that of one that fails.
func TestOutlineWork(t *testing.T) {
	be := binary.BigEndian
	font := func(parts int) *Font {
		tables := fontTables(t, "composite.ttf")
		glyf := []byte{0, 1, 0, 0, 0, 0, 0, 100, 0, 100, 0, 2, 0, 0, 1, 1, 1,
			0, 0, 0, 100, 0, 0, 0, 0, 0, 0, 0, 100, 0} // a triangle
		first := len(glyf)
		glyf = append(glyf, 0xff, 0xff, 0, 0, 0, 0, 0, 100, 0, 100)
		for i := range parts {
			flags := uint16(compArgsXY)
			if i < parts-1 {
				flags |= 0x20
			}
			glyf = be.AppendUint16(glyf, flags)
			glyf = append(glyf, 0, 0, 0, 0)
		}
		n := int(be.Uint16(tables["maxp"][4:]))
		loca := be.AppendUint32(nil, 0)
		loca = be.AppendUint32(loca, uint32(first))
		for range n - 1 {
			loca = be.AppendUint32(loca, uint32(len(glyf)))
		}
		head := append([]byte(nil), tables["head"]...)
		be.PutUint16(head[50:], 1)
		tables["glyf"], tables["loca"], tables["head"] = glyf, loca, head
		f, err := Parse(aliasFont(tables))
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	var o Outline
	f := font(100)
	if err := f.LoadGlyph(0, &o); err != nil || o.Work() < 3 || o.Work() > 50 {
		t.Errorf("a triangle: %v, work %d", err, o.Work())
	}
	if err := f.LoadGlyph(1, &o); err != nil || o.Work() < 300 || len(o.Segments) != 300 && len(o.Segments) != 400 {
		t.Errorf("100 triangles: %v, work %d, %d segments", err, o.Work(), len(o.Segments))
	}
	if err := font(maxComponents+10).LoadGlyph(1, &o); err == nil || o.Work() < 3*maxComponents {
		t.Errorf("too many parts: %v, work %d", err, o.Work())
	}
	if f.LoadGlyph(0xffff, &o); o.Work() != 0 {
		t.Errorf("no glyph: work %d", o.Work())
	}

	// A charstring of a font with CFF outlines.
	f, err := Parse(mustReadF("testdata/seac.otf"))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.LoadGlyph(1, &o); err != nil || o.Work() == 0 {
		t.Errorf("CFF: %v, work %d", err, o.Work())
	}
}
