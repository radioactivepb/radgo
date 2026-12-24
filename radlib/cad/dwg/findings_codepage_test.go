package dwg

import (
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// withCodePage returns the file b with the code page number page in its
// header.
func withCodePage(b []byte, page byte) []byte {
	b = slices.Clone(b)
	b[0x13], b[0x14] = page, 0
	if Version(b[:6]) == R2000 {
		const end = 0x19 + 5*9 // after the five locators
		crc := crc8(0, b[:end]) ^ crcXor5
		b[end], b[end+1] = byte(crc), byte(crc>>8)
	}
	return b
}

// R2000 and R2004 store text in the code page whose number is at 0x13 of the
// file (§3.2.5, §4.1). Read takes every one for Windows-1252, 30, where
// cad/dxf's Read goes by $DWGCODEPAGE. The specification has no table of the
// numbers. In the files that CAD programs saved with a DXF file beside them, 28
// goes with ANSI_1250, 29 with ANSI_1251 and 30 with ANSI_1252.
func TestFindingCodePage(t *testing.T) {
	for _, c := range []struct {
		page   byte
		stored string
		want   string
	}{
		{28, "\xA3\xF3d\x9F", "Łódź"},
		{29, "\xD1\xF5\xE5\xEC\xE0", "Схема"},
		{30, "45\xB0 \xFC", "45° ü"},
	} {
		for _, ver := range []Version{R2000, R2004} {
			x := newBlockFile(t, ver)
			p := simple(typeText, nil)
			p.fields = func(o *object, _ []uint64, _ uint64) { textFields(o, x.style, 1, 2, c.stored) }
			x.model(p)
			d, _, err := expanding(withCodePage(x.file(t), c.page), ReadOptions{})
			if err != nil || len(d.Entities) != 1 {
				t.Errorf("%s, code page %d: %v", ver, c.page, err)
				continue
			}
			if got := d.Entities[0].(*drawing.Text).Value; got != c.want {
				t.Errorf("%s, code page %d: text %q, want %q", ver, c.page, got, c.want)
			}
		}
	}
}
