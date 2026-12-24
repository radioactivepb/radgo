package sysfont

import (
	"bytes"
	"encoding/binary"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

var be = binary.BigEndian

// u16s returns v as big-endian bytes.
func u16s(v ...uint16) (b []byte) {
	for _, x := range v {
		b = be.AppendUint16(b, x)
	}
	return b
}

// withTables returns font, a TrueType font, with the tables of tables put
// in place of its own or added to them; a nil one is left out.
func withTables(font []byte, tables map[string][]byte) []byte {
	all := map[string][]byte{}
	for i := range int(be.Uint16(font[4:])) {
		r := font[12+16*i:]
		off, n := be.Uint32(r[8:]), be.Uint32(r[12:])
		all[string(r[:4])] = font[off : off+n]
	}
	maps.Copy(all, tables)
	maps.DeleteFunc(all, func(_ string, b []byte) bool { return b == nil })
	out := slices.Concat(font[:4], u16s(uint16(len(all)), 0, 0, 0))
	var body []byte
	for _, t := range slices.Sorted(maps.Keys(all)) {
		out = append(out, t...)
		out = append(out, 0, 0, 0, 0)
		out = be.AppendUint32(out, uint32(12+16*len(all)+len(body)))
		out = be.AppendUint32(out, uint32(len(all[t])))
		body = append(body, all[t]...)
		for len(body)%4 != 0 {
			body = append(body, 0)
		}
	}
	return append(out, body...)
}

// ascii is the printable ASCII characters, for makeFont: glyph 1 is the
// space, glyph r-31 the character r.
var ascii = []uint16{' ', '~'}

// advances returns font, made by makeFont with glyphs glyphs, with those
// advances: of glyph g, width(g).
func advances(font []byte, glyphs int, width func(g int) uint16) []byte {
	var hmtx []byte
	for g := range glyphs {
		hmtx = append(hmtx, u16s(width(g), 0)...)
	}
	hhea := slices.Concat(u16s(1, 0, 800, 0xff38, 0, 500), make([]byte, 22), u16s(uint16(glyphs)))
	return withTables(font, map[string][]byte{"hhea": hhea, "hmtx": hmtx})
}

// cmap12 returns a cmap with one format 12 subtable of the Windows
// encoding, mapping each character of chars to the glyph beside it.
func cmap12(chars map[rune]uint16) []byte {
	b := slices.Concat(u16s(0, 1, 3, 10), be.AppendUint32(nil, 12))
	b = append(b, u16s(12, 0)...)
	b = be.AppendUint32(b, uint32(16+12*len(chars)))
	b = be.AppendUint32(b, 0)
	b = be.AppendUint32(b, uint32(len(chars)))
	for _, r := range slices.Sorted(maps.Keys(chars)) {
		b = be.AppendUint32(b, uint32(r))
		b = be.AppendUint32(b, uint32(r))
		b = be.AppendUint32(b, uint32(chars[r]))
	}
	return b
}

// weightAxis returns an fvar table with the axes, each a tag and its
// smallest, default and largest value.
type axis struct {
	tag          string
	lo, def, max float64
}

func fvar(axes ...axis) []byte {
	b := u16s(1, 0, 16, 2, uint16(len(axes)), 20, 0, 4)
	for _, a := range axes {
		b = append(b, a.tag...)
		for _, v := range []float64{a.lo, a.def, a.max} {
			b = be.AppendUint32(b, uint32(int32(math.Round(v*65536))))
		}
		b = append(b, u16s(0, 256)...)
	}
	return b
}

// weighted returns a font of family, of the weight of OS/2 weight.
func weighted(family string, weight uint16, italic bool) []byte {
	os2 := make([]byte, 96)
	be.PutUint16(os2, 4)
	be.PutUint16(os2[4:], weight)
	be.PutUint16(os2[6:], 5)
	be.PutUint16(os2[62:], 0x40)
	if italic {
		be.PutUint16(os2[62:], 1)
	}
	return withTables(makeFont(family, ascii...), map[string][]byte{"OS/2": os2})
}

// variableFont returns a font of family with a weight axis from lo to hi,
// whose default instance has the weight def.
func variableFont(family string, lo, def, hi uint16) []byte {
	return withTables(weighted(family, def, false), map[string][]byte{
		"fvar": fvar(axis{"wght", float64(lo), float64(def), float64(hi)}),
		"gvar": make([]byte, 20),
	})
}

// scanOne returns what Scan says of the one font of data.
func scanOne(t *testing.T, data []byte, what ...string) Font {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "f.ttf"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	fonts := Scan(dir)
	if len(fonts) != 1 {
		t.Fatalf("%q: Scan found %d fonts, want 1", what, len(fonts))
	}
	return fonts[0]
}

// Scan says whether a font is monospaced, for a terminal's list of fonts
// (#292).
func TestScanMonospaced(t *testing.T) {
	const n = 96 // glyphs of an ASCII font
	even := func(int) uint16 { return 600 }
	mono := advances(makeFont("Mono", ascii...), n, even)

	// Half width letters and full width ideographs, as a CJK "Mono"
	// font has them.
	cjk := advances(makeFont("CJK Mono", ' ', '~', 0x4e00, 0x4e40), n+65, func(g int) uint16 {
		if g < n {
			return 500
		}
		return 1000
	})

	// The same with its letters thousands of glyphs apart, past what is
	// read of hmtx in one piece.
	const many = 40001
	apart := map[rune]uint16{'i': 3, 'l': 5000, 'W': 12000, '0': 20000, '.': 30000, ' ': 40000}
	scattered := func(wideW bool) []byte {
		f := advances(makeFont("Far Mono", ascii...), many, func(g int) uint16 {
			if wideW && g == int(apart['W']) || g == 4 {
				return 1000
			}
			return 500
		})
		maxp := slices.Concat(u16s(1, 0, many), make([]byte, 26))
		return withTables(f, map[string][]byte{"maxp": maxp, "cmap": cmap12(apart)})
	}

	symbol := func() []byte {
		f := slices.Clone(mono)
		// The encoding record is the only one: 3, 1 becomes 3, 0.
		i := bytes.Index(f, u16s(0, 1, 3, 1, 0, 12))
		f[i+7] = 0
		return f
	}()
	oneGlyph := func() []byte {
		m := map[rune]uint16{}
		for _, r := range "ilW0. " {
			m[r] = 1
		}
		return withTables(mono, map[string][]byte{"cmap": cmap12(m)})
	}()

	for _, tc := range []struct {
		name string
		font []byte
		want bool
	}{
		{"monospaced", mono, true},
		{"one advance for all glyphs", makeFont("Mono", ascii...), true},
		{"a wide W", advances(makeFont("Prop", ascii...), n, func(g int) uint16 {
			if g == 'W'-31 {
				return 900
			}
			return 600
		}), false},
		{"a narrow full stop", advances(makeFont("Prop", ascii...), n, func(g int) uint16 {
			if g == '.'-31 {
				return 300
			}
			return 600
		}), false},
		{"half and full width", cjk, true},
		{"letters far apart", scattered(false), true},
		{"letters far apart, a wide W", scattered(true), false},
		{"emoji: digits and no letters", makeFont("Emoji", ' ', ' ', '#', '#', '0', '9'), false},
		{"no space", makeFont("Letters", '.', '~'), false},
		{"symbol encoding", symbol, false},
		{"one glyph for everything", oneGlyph, false},
		{"zero advances", advances(makeFont("Blank", ascii...), n, func(int) uint16 { return 0 }), false},
	} {
		if f := scanOne(t, tc.font); f.Monospaced != tc.want {
			t.Errorf("%s: Monospaced = %v, want %v", tc.name, f.Monospaced, tc.want)
		}
	}
}

func TestScanColor(t *testing.T) {
	plain := makeFont("Colour", ascii...)
	some := make([]byte, 16)
	for _, tc := range []struct {
		tables []string
		want   bool
	}{
		{nil, false},
		{[]string{"COLR", "CPAL"}, true},
		{[]string{"sbix"}, true},
		{[]string{"SVG "}, true},
		{[]string{"CBDT", "CBLC"}, true},
		{[]string{"CBDT"}, false}, // no index to find the bitmaps with
		{[]string{"EBDT", "EBLC"}, false},
		{[]string{"bdat", "bloc"}, false},
	} {
		add := map[string][]byte{}
		for _, t := range tc.tables {
			add[t] = some
		}
		if f := scanOne(t, withTables(plain, add)); f.Color != tc.want {
			t.Errorf("%q: Color = %v, want %v", tc.tables, f.Color, tc.want)
		}
	}
}

func TestScanVariable(t *testing.T) {
	plain := weighted("Var", 400, false)
	gvar := make([]byte, 20)
	with := func(fv []byte) []byte {
		return withTables(plain, map[string][]byte{"fvar": fv, "gvar": gvar})
	}
	for _, tc := range []struct {
		name     string
		font     []byte
		variable bool
		min, max int
	}{
		{"static", plain, false, 0, 0},
		{"weight", with(fvar(axis{"wght", 100, 400, 900})), true, 100, 900},
		{"weight after width", with(fvar(axis{"wdth", 50, 100, 200}, axis{"wght", 200, 400, 700})), true, 200, 700},
		{"rounded", with(fvar(axis{"wght", 99.6, 400, 900.4})), true, 100, 900},
		{"CFF2 outlines", withTables(plain, map[string][]byte{"fvar": fvar(axis{"wght", 100, 400, 900}), "CFF2": {2, 0, 5, 0, 0}}), true, 100, 900},
		{"width only", with(fvar(axis{"wdth", 50, 100, 200})), true, 0, 0},
		{"nothing to vary", withTables(plain, map[string][]byte{"fvar": fvar(axis{"wght", 100, 400, 900})}), true, 0, 0},
		{"Skia's units", with(fvar(axis{"wght", 0.48, 1, 3.2})), true, 0, 0},
		{"past 1000", with(fvar(axis{"wght", 100, 400, 2000})), true, 0, 0},
		{"leaves out the font's weight", with(fvar(axis{"wght", 500, 500, 900})), true, 0, 0},
		{"no axes", with(fvar()), false, 0, 0},
	} {
		f := scanOne(t, tc.font)
		if f.Variable != tc.variable || f.MinWeight != tc.min || f.MaxWeight != tc.max {
			t.Errorf("%s: Variable = %v, weights %d to %d; want %v, %d to %d",
				tc.name, f.Variable, f.MinWeight, f.MaxWeight, tc.variable, tc.min, tc.max)
		}
	}
}

// A font that Scan returned before it looked into cmap, hmtx and fvar is
// still returned, with the same names, whatever those hold (#292).
func TestScanBadTraitTables(t *testing.T) {
	base := variableFont("Bad", 100, 400, 900)
	want := scanOne(t, base)
	if !want.Monospaced || !want.Variable || want.MaxWeight != 900 {
		t.Fatalf("the good font: %+v", want)
	}
	record := func(table string, fields ...uint16) []byte {
		return slices.Concat(u16s(0, 1, 3, 1), u16s(fields...))
	}
	huge := be.AppendUint32(u16s(0, 1, 3, 10, 0, 12, 12, 0), 0xffffffff)
	huge = be.AppendUint32(be.AppendUint32(huge, 0), 0xffffffff)
	bad := map[string][][]byte{
		"cmap": {
			{}, {0}, u16s(0, 0xffff), record("cmap", 0xffff, 0xffff), record("cmap", 0, 12),
			record("cmap", 0, 12, 4), record("cmap", 0, 12, 4, 0, 0, 0xfffe), huge,
			slices.Concat(u16s(0, 1, 3, 1, 0, 12), u16s(6, 10, 0, 0, 0xffff)),
		},
		"hmtx": {{}, {1}, u16s(500)},
		"hhea": {slices.Concat(u16s(1, 0, 800, 0xff38, 0, 500), make([]byte, 22), u16s(0))},
		"fvar": {
			{}, {0, 1}, u16s(1, 0, 16, 2, 0xffff, 20, 0, 0), u16s(1, 0, 0xffff, 2, 1, 20, 0, 0),
			u16s(1, 0, 16, 2, 64, 0xffff, 0, 0), fvar(axis{"wght", 100, 400, 900})[:30],
		},
	}
	check := func(name string, font []byte) {
		t.Helper()
		f := scanOne(t, font, name)
		if f.Family != want.Family || f.Style != want.Style {
			t.Errorf("%s: %q %+v, want %q %+v", name, f.Family, f.Style, want.Family, want.Style)
		}
		if f.MaxWeight != 0 && (f.MinWeight < 1 || f.MaxWeight > 1000) {
			t.Errorf("%s: weights %d to %d", name, f.MinWeight, f.MaxWeight)
		}
	}
	for table, values := range bad {
		for i, v := range values {
			check(table+" "+string(rune('a'+i)), withTables(base, map[string][]byte{table: v}))
		}
		if table != "hhea" { // Parse needs it
			check(table+" missing", withTables(base, map[string][]byte{table: nil}))
		}
	}
	// Lengths far past the end of the file, and every byte of the tables
	// set to 0xff in turn.
	for i := range int(be.Uint16(base[4:])) {
		r := 12 + 16*i
		tag := string(base[r : r+4])
		if !slices.Contains([]string{"cmap", "hmtx", "fvar", "gvar"}, tag) {
			continue
		}
		long := slices.Clone(base)
		be.PutUint32(long[r+12:], 0xffffffff)
		check(tag+" long", long)
		off, n := int(be.Uint32(base[r+8:])), int(be.Uint32(base[r+12:]))
		for k := off; k < off+n; k++ {
			b := slices.Clone(base)
			b[k] = 0xff
			check(tag+" byte", b)
		}
	}
}

// Match finds the weights a variable font can be drawn at, and keeps a
// static face that has the weight by itself (#292).
func TestMatchVariable(t *testing.T) {
	// Files that sort before or after each other, for the order among
	// equally close faces.
	for _, tc := range []struct {
		name   string
		files  map[string][]byte
		weight int
		italic bool
		want   string
	}{
		{"a weight in the axis", map[string][]byte{
			"semibold.ttf": weighted("Fam", 600, false), "var.ttf": variableFont("Fam", 100, 400, 900),
		}, 700, false, "var.ttf"},
		{"a static face has it", map[string][]byte{
			"semibold.ttf": weighted("Fam", 600, false), "var.ttf": variableFont("Fam", 100, 400, 900),
		}, 600, false, "semibold.ttf"},
		// The variable font sorts first: its default is the lighter.
		{"a static face has it, listed later", map[string][]byte{
			"bold.ttf": weighted("Fam", 700, false), "a-var.ttf": variableFont("Fam", 100, 400, 900),
		}, 700, false, "bold.ttf"},
		{"a variable font with a light default", map[string][]byte{
			"a-var.ttf": variableFont("Fam", 100, 100, 900), "regular.ttf": weighted("Fam", 400, false),
		}, 400, false, "regular.ttf"},
		// Both are regular as they are: the order of Scan, as before.
		{"both regular, variable first", map[string][]byte{
			"a-var.ttf": variableFont("Fam", 100, 400, 900), "regular.ttf": weighted("Fam", 400, false),
		}, 400, false, "a-var.ttf"},
		{"both regular, static first", map[string][]byte{
			"var.ttf": variableFont("Fam", 100, 400, 900), "a-regular.ttf": weighted("Fam", 400, false),
		}, 400, false, "a-regular.ttf"},
		{"past the axis, as close as a static face", map[string][]byte{
			"a-var.ttf": variableFont("Fam", 400, 400, 600), "semibold.ttf": weighted("Fam", 600, false),
		}, 700, false, "semibold.ttf"},
		{"past the axis, closer than a static face", map[string][]byte{
			"medium.ttf": weighted("Fam", 500, false), "var.ttf": variableFont("Fam", 400, 400, 600),
		}, 700, false, "var.ttf"},
		{"two variable fonts", map[string][]byte{
			"a-light.ttf": variableFont("Fam", 100, 200, 900), "regular.ttf": variableFont("Fam", 100, 400, 900),
		}, 700, false, "regular.ttf"},
		{"italic comes first", map[string][]byte{
			"italic.ttf": weighted("Fam", 400, true), "var.ttf": variableFont("Fam", 100, 400, 900),
		}, 700, true, "italic.ttf"},
	} {
		dir := t.TempDir()
		for name, data := range tc.files {
			if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		fonts := Scan(dir)
		if len(fonts) != len(tc.files) {
			t.Fatalf("%s: %d fonts", tc.name, len(fonts))
		}
		idx := NewIndex(fonts, nil)
		match := map[string]func() (Font, bool){
			"Match": func() (Font, bool) { return Match(fonts, []string{"Fam"}, tc.weight, tc.italic) },
			"Index.Match": func() (Font, bool) {
				return idx.Match('a', []string{"Fam"}, tc.weight, tc.italic)
			},
			"Index.MatchText, any family": func() (Font, bool) {
				return idx.MatchText("abc", nil, tc.weight, tc.italic)
			},
		}
		for how, m := range match {
			if f, ok := m(); !ok || filepath.Base(f.Path) != tc.want {
				t.Errorf("%s: %s(%d) = %s, want %s", tc.name, how, tc.weight, filepath.Base(f.Path), tc.want)
			}
		}
	}
}
