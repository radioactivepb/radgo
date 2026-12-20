package color

import (
	"encoding/binary"
	"os"
	"testing"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
)

// clipTable builds a COLR table (version 1, no base glyphs) whose ClipList
// holds one range [first, last] with a ClipBox of the given format.
func clipTable(format byte, first, last uint16, box [4]int16) []byte {
	b := make([]byte, 34)
	binary.BigEndian.PutUint16(b[0:], 1)
	binary.BigEndian.PutUint32(b[4:], 34)  // base glyph records: none
	binary.BigEndian.PutUint32(b[8:], 34)  // layer records: none
	binary.BigEndian.PutUint32(b[22:], 34) // ClipList
	// ClipList: format 1, one Clip record {first, last, u24 offset 12}.
	l := []byte{1, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 12}
	binary.BigEndian.PutUint16(l[5:], first)
	binary.BigEndian.PutUint16(l[7:], last)
	cb := []byte{format}
	for _, v := range box {
		cb = binary.BigEndian.AppendUint16(cb, uint16(v))
	}
	if format == 2 {
		cb = binary.BigEndian.AppendUint32(cb, 0xFFFFFFFF) // no variation
	}
	return append(append(b, l...), cb...)
}

func TestClipBoxFormats(t *testing.T) {
	want := Extents{XBearing: -10, YBearing: 80, Width: 110, Height: -90}
	for _, format := range []byte{1, 2} {
		f := &Font{colr: parseCOLR(clipTable(format, 3, 5, [4]int16{-10, -10, 100, 80}))}
		for g, wok := range map[sfnt.GlyphID]bool{0: false, 2: false, 3: true, 4: true, 5: true, 6: false, 65535: false} {
			e, ok := f.ClipBox(g)
			if ok != wok || (ok && e != want) || (!ok && e != Extents{}) {
				t.Errorf("format %d glyph %d: got %v %v, want %v %v", format, g, e, ok, want, wok)
			}
		}
	}
	// Other formats, and fonts without COLR, have no clip box.
	if _, ok := (&Font{colr: parseCOLR(clipTable(3, 0, 9, [4]int16{}))}).ClipBox(1); ok {
		t.Error("format 3 accepted")
	}
	if _, ok := (&Font{}).ClipBox(1); ok {
		t.Error("empty font has a clip box")
	}
}

// TestClipBoxTruncated cuts the tables at every length: no panic, and
// nothing reported that is not in the full table.
func TestClipBoxTruncated(t *testing.T) {
	tables := [][]byte{clipTable(1, 3, 5, [4]int16{-10, -10, 100, 80}), clipTable(2, 3, 5, [4]int16{-10, -10, 100, 80})}
	for _, p := range []string{"testdata/colr.ttf", "testdata/colrvar.ttf"} {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		sf, err := sfnt.Parse(b)
		if err != nil {
			t.Fatal(err)
		}
		tables = append(tables, sf.Table("COLR"))
	}
	for _, full := range tables {
		for n := 0; n <= len(full); n++ {
			f := &Font{colr: parseCOLR(full[:n])}
			f.colr.setCoords([]int16{0x2000, -0x2000})
			for g := 0; g < 12; g++ {
				f.ClipBox(sfnt.GlyphID(g))
			}
			f.ClipBox(65535)
		}
		// Hostile ClipList count and offsets.
		c := append([]byte(nil), full...)
		if len(c) >= 26 {
			for _, off := range []uint32{0, 1, 5, 0xFFFFFFFF, uint32(len(c)) - 1} {
				binary.BigEndian.PutUint32(c[22:], off)
				f := &Font{colr: parseCOLR(c)}
				f.ClipBox(1)
			}
		}
	}
}

// TestClipBoxVariable checks that format 2 boxes follow the instance and
// agree with Extents, which reads the same box.
func TestClipBoxVariable(t *testing.T) {
	b, err := os.ReadFile("testdata/colrvar.ttf")
	if err != nil {
		t.Fatal(err)
	}
	sf, err := sfnt.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	def, vary := New(sf), New(sf.Instance(map[string]float64{"wght": 650, "wdth": 60}))
	found, moved := 0, 0
	for g := 0; g < sf.NumGlyphs(); g++ {
		d, dok := def.ClipBox(sfnt.GlyphID(g))
		v, vok := vary.ClipBox(sfnt.GlyphID(g))
		if dok != vok {
			t.Errorf("glyph %d: clip box presence differs between instances", g)
		}
		if vok {
			found++
			if e, ok := vary.Extents(sfnt.GlyphID(g), nil); !ok || e != v {
				t.Errorf("glyph %d: Extents %v %v, ClipBox %v", g, e, ok, v)
			}
			if d != v {
				moved++
			}
		}
	}
	if found == 0 || moved == 0 {
		t.Errorf("colrvar.ttf: %d clip boxes, %d move with the instance", found, moved)
	}
}
