package dwg

import (
	"bytes"
	"encoding/hex"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// The values here were read from drawings AutoCAD 2004 saved in the
// AutoCAD 2000 format on 2026-12-23 (PROVENANCE.md, "Observed").

// secondHeader gives the bytes AutoCAD wrote for one of them, but for
// the eight bytes after the CRC.
func TestSecondHeaderObserved(t *testing.T) {
	want, _ := hex.DecodeString("D47B21CE28939FBF53244009123CAA01" +
		"6F00000009D540001050CC4C0C4D4000" +
		"00000003C05191E00418003B46000008" +
		"0080000045B480000014040000089654" +
		"00006440E812815615ED0E0100BD0101" +
		"3901022F010331" + "01042B010533010634" +
		"010729010835010937010AAC010B2301" + "0C40010D3F138E" + "0000000000000000" +
		"2B84DE31D76C6040ACDBBFF6EDC355FE")
	start := append([]byte("AC1015"), 0, 0, 0, 0, 0, 0x0F, 1, 0xDC, 0, 0, 0, 25, 0, 30, 0)
	got := secondHeader(0x5527, start,
		[][2]int{{0x463B, 0x220}, {0x485B, 0x105}, {0x5496, 0x91}, {}, {}, {0x61, 0x7B}},
		[14]uint64{0xBD, 0x39, 0x2F, 0x31, 0x2B, 0x33, 0x34, 0x29, 0x35, 0x37, 0xAC, 0x23, 0x40, 0x3F})
	if !bytes.Equal(got, want) {
		t.Fatalf("got\n% X\nwant\n% X", got, want)
	}
}

// The extended data of a TrueType text style, whose code page is
// big-endian. With the bytes the other way round it reads as page 7680.
func TestStyleEEDObserved(t *testing.T) {
	want, _ := hex.DecodeString("0005001E417269616C4722000002")
	if got := eedLong(eedString(nil, []byte("Arial"), 30), 0x2000022); !bytes.Equal(got, want) {
		t.Fatalf("got % X, want % X", got, want)
	}
}

// Values in whole files where the spec is silent or differs from what
// AutoCAD writes.
func TestObjectsObserved(t *testing.T) {
	d := &drawing.Drawing{Units: drawing.Millimeters, Max: drawing.Point{X: 100, Y: 50}}
	d.Entities = []drawing.Entity{&drawing.Hatch{Loops: [][]drawing.Vertex{{{}, {P: drawing.Point{X: 1}}, {P: drawing.Point{X: 1, Y: 1}}}}}}
	b, err := build(d)
	if err != nil {
		t.Fatal(err)
	}
	f, err := readDWG(b)
	if err != nil {
		t.Fatal(err)
	}
	n := map[int]int{}
	for _, at := range f.omap {
		o, err := f.readObject(at)
		if err != nil {
			t.Fatal(err)
		}
		n[o.typ]++
		r := o.main
		switch o.typ {
		case typeDimstyleCtl: // count, then a byte 0
			if c, x := r.bl(), r.rc(); c != 1 || x != 0 || r.err != nil {
				t.Errorf("DIMSTYLE control: %d entries, then %d, %v", c, x, r.err)
			}
		case typeLayer: // on, plotted, default weight: AutoCAD writes 1008
			r.text()
			r.bit()
			r.bs()
			r.bit()
			if v := r.bs(); v != 1008 {
				t.Errorf("layer flags %d, want 1008", v)
			}
		}
	}
	if n[typeHatch] != 1 {
		t.Errorf("%d objects of type 0x4E (HATCH)", n[typeHatch])
	}
}
