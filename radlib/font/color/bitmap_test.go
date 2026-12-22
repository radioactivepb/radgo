package color

import (
	"encoding/binary"
	"sort"
	"testing"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
)

// buildFont wraps tables in a minimal sfnt with numGlyphs glyphs and no
// outlines.
func buildFont(t testing.TB, numGlyphs int, tables map[string][]byte) *Font {
	t.Helper()
	head := make([]byte, 54)
	binary.BigEndian.PutUint32(head[0:], 0x00010000)
	binary.BigEndian.PutUint32(head[12:], 0x5F0F3CF5)
	binary.BigEndian.PutUint16(head[18:], 1000) // unitsPerEm
	maxp := make([]byte, 6)
	binary.BigEndian.PutUint32(maxp[0:], 0x00005000)
	binary.BigEndian.PutUint16(maxp[4:], uint16(numGlyphs))
	hhea := make([]byte, 36)
	binary.BigEndian.PutUint32(hhea[0:], 0x00010000)
	binary.BigEndian.PutUint16(hhea[34:], 1)
	all := map[string][]byte{"head": head, "maxp": maxp, "hhea": hhea, "hmtx": {3, 0xE8, 0, 0}}
	_, cblc := tables["CBLC"]
	_, sbix := tables["sbix"]
	if !cblc && !sbix {
		// Outline-less fonts need a bitmap table; give COLR-only test
		// fonts an empty glyf with all-zero short loca offsets.
		all["glyf"] = []byte{}
		all["loca"] = make([]byte, 2*(numGlyphs+1))
	}
	for k, v := range tables {
		all[k] = v
	}
	var tags []string
	for k := range all {
		tags = append(tags, k)
	}
	sort.Strings(tags)
	out := make([]byte, 12+16*len(tags))
	binary.BigEndian.PutUint32(out[0:], 0x00010000)
	binary.BigEndian.PutUint16(out[4:], uint16(len(tags)))
	for i, tg := range tags {
		rec := out[12+16*i:]
		copy(rec, tg)
		binary.BigEndian.PutUint32(rec[8:], uint32(len(out)))
		binary.BigEndian.PutUint32(rec[12:], uint32(len(all[tg])))
		out = append(out, all[tg]...)
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
	}
	sf, err := sfnt.Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	return New(sf)
}

// TestCBDTRecords is HarfBuzz's test_hb_ot_color_png_cbdt_records: index
// subtable records out of order and overlapping; a glyph belongs to the
// first record that covers it. Images of the Nth record are N bytes long.
func TestCBDTRecords(t *testing.T) {
	lengths := []int{3, 2, 2, 3, 1, 1, 3, 3, 0}
	cblc := []byte{
		0, 3, 0, 0, // version
		0, 0, 0, 1, // numSizes
		0, 0, 0, 8 + 48, // indexSubtableArrayOffset
		0, 0, 0, 78, // indexTablesSize
		0, 0, 0, 3, // numberOfIndexSubtables
		0, 0, 0, 0, // colorRef
		0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, // hori
		0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, // vert
		0, 0, 0, 7, // startGlyphIndex, endGlyphIndex
		32, 32, 32, 1, // ppemX, ppemY, bitDepth, flags
		0, 4, 0, 5, 0, 0, 0, 24,
		0, 1, 0, 2, 0, 0, 0, 38,
		0, 0, 0, 7, 0, 0, 0, 52,
		0, 3, 0, 19, 0, 0, 0, 4, 0, 0, 0, 8, 0, 16,
		0, 3, 0, 19, 0, 0, 0, 4 + 64, 0, 0, 0, 8, 0, 16,
		0, 3, 0, 19, 0, 0, 0, 4 + 128, 0, 0, 0, 8, 0, 16, 0, 24, 0, 32, 0, 40, 0, 48, 0, 56, 0, 64,
	}
	cbdt := make([]byte, 4+3*64)
	cbdt[1] = 3
	for i := 0; i < 3*8; i++ {
		cbdt[4+8*i+3] = byte(i/8 + 1) // GlyphBitmapDataFormat19 dataLen
	}
	f := buildFont(t, 9, map[string][]byte{"CBLC": cblc, "CBDT": cbdt})
	for g, want := range lengths {
		if got := len(f.PNG(sfnt.GlyphID(g), 0)); got != want {
			t.Errorf("glyph %d: %d bytes, want %d", g, got, want)
		}
		// Format 19 with index format 3 has no metrics: not painted.
		if f.Paint(sfnt.GlyphID(g), &tracePainter{}, nil) {
			t.Errorf("glyph %d painted", g)
		}
	}
}

// TestCBDTMaxStrikes: strikes past the 256th are ignored, as HarfBuzz.
func TestCBDTMaxStrikes(t *testing.T) {
	length := func(n int) int {
		arr := 8 + 48*n
		cblc := make([]byte, arr+8+12)
		cblc[1] = 3
		binary.BigEndian.PutUint32(cblc[4:], uint32(n))
		p := cblc[arr-48:]
		binary.BigEndian.PutUint32(p, uint32(arr))
		p[11] = 1
		p[44], p[45], p[46], p[47] = 32, 32, 32, 1
		p = cblc[arr:]
		p[7] = 8
		p = p[8:]
		p[1], p[3], p[7], p[11] = 3, 19, 4, 8
		cbdt := []byte{0, 3, 0, 0, 0, 0, 0, 1}
		f := buildFont(t, 1, map[string][]byte{"CBLC": cblc, "CBDT": append(cbdt, 0, 0, 0, 0)})
		return len(f.PNG(0, 0))
	}
	for _, c := range [][2]int{{1, 1}, {256, 1}, {257, 0}} {
		if got := length(c[0]); got != c[1] {
			t.Errorf("%d strikes: %d bytes, want %d", c[0], got, c[1])
		}
	}
}

// TestSbixMissingInStrike: a glyph the chosen strike has no image for is
// taken from the next larger strike that has one (radgo #108: Apple Color
// Emoji of macOS 26). Glyph 1 is in every strike, 2 not in the 40 and 52
// ones, 3 only in the 20 one, 4 in none. IsColorGlyph asks the largest.
func TestSbixMissingInStrike(t *testing.T) {
	ppems := []int{20, 40, 52, 64}
	has := func(ppem, g int) bool {
		switch g {
		case 1:
			return true
		case 2:
			return ppem == 20 || ppem == 64
		case 3:
			return ppem == 20
		}
		return false
	}
	const glyphs = 5
	u16 := binary.BigEndian.AppendUint16
	u32 := binary.BigEndian.AppendUint32
	sbix := u32(u16(u16(nil, 1), 1), uint32(len(ppems)))
	var strikes []byte
	for _, ppem := range ppems {
		sbix = u32(sbix, uint32(8+4*len(ppems)+len(strikes)))
		off, images := u16(u16(nil, uint16(ppem)), 72), []byte(nil)
		for g := 0; g <= glyphs; g++ {
			off = u32(off, uint32(4+4*(glyphs+1)+len(images)))
			if g < glyphs && has(ppem, g) {
				png := make([]byte, 32) // read as a PNG signature and IHDR
				binary.BigEndian.PutUint32(png[16:], uint32(ppem))
				binary.BigEndian.PutUint32(png[20:], uint32(ppem))
				images = append(append(images, 0, 0, 0, 0, 'p', 'n', 'g', ' '), png...)
			}
		}
		strikes = append(append(strikes, off...), images...)
	}
	f := buildFont(t, glyphs, map[string][]byte{"sbix": append(sbix, strikes...)})
	for _, tc := range []struct{ g, ppem, want int }{
		{1, 20, 20}, {1, 41, 52}, {1, 0, 64}, {1, 100, 64},
		{2, 18, 20}, {2, 30, 64}, {2, 52, 64}, {2, 0, 64},
		{3, 20, 20}, {3, 52, 0}, {3, 0, 0},
		{4, 52, 0}, {4, 0, 0},
	} {
		got := 0
		if png := f.PNG(sfnt.GlyphID(tc.g), tc.ppem); png != nil {
			got = int(binary.BigEndian.Uint32(png[16:]))
		}
		if got != tc.want {
			t.Errorf("glyph %d at %d ppem: image of %d pixels, want %d", tc.g, tc.ppem, got, tc.want)
		}
		if is := f.IsColorGlyph(sfnt.GlyphID(tc.g)); is != (tc.g == 1 || tc.g == 2) {
			t.Errorf("IsColorGlyph(%d) = %v", tc.g, is)
		}
		// Every strike's image fills the em here, so the bounds do not
		// depend on which one is used.
		if ext, ok := f.Extents(sfnt.GlyphID(tc.g), &PaintOptions{PPEM: tc.ppem}); ok != (tc.want != 0) || ok && ext.Width != 1000 {
			t.Errorf("Extents(%d) at %d ppem = %+v, %v", tc.g, tc.ppem, ext, ok)
		}
	}
}
