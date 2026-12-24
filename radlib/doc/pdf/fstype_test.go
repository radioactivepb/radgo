package pdf

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
)

// patchOS2 returns a copy of the font file b with its OS/2 table changed
// by edit, which gets the table's directory record and the whole file. The
// tables stay where they are; the checksum is brought up to date.
func patchOS2(t *testing.T, b []byte, edit func(rec, file []byte)) []byte {
	t.Helper()
	be := binary.BigEndian
	out := bytes.Clone(b)
	for i := range int(be.Uint16(out[4:])) {
		rec := out[12+16*i:][:16]
		if string(rec[:4]) != "OS/2" {
			continue
		}
		edit(rec, out)
		off, n := int(be.Uint32(rec[8:])), int(be.Uint32(rec[12:]))
		table := make([]byte, (n+3)&^3)
		copy(table, out[off:off+n])
		var sum uint32
		for p := 0; p < len(table); p += 4 {
			sum += be.Uint32(table[p:])
		}
		be.PutUint32(rec[4:], sum)
		return out
	}
	t.Fatal("the test font has no OS/2 table")
	return nil
}

func setFSType(v uint16) func(rec, file []byte) {
	return func(rec, file []byte) {
		binary.BigEndian.PutUint16(file[binary.BigEndian.Uint32(rec[8:])+8:], v)
	}
}

// Issue #293: fsType is a big-endian uint16, and only its high byte was
// looked at, so restricted license fonts were embedded without a word.
func TestLoadFontFSType(t *testing.T) {
	font, err := os.ReadFile("../../font/sfnt/testdata/dejavu-subset.ttf")
	if err != nil {
		t.Fatal(err)
	}
	type tc struct {
		name    string
		edit    func(rec, file []byte)
		refused string // a part of the message, or "" if the font is embedded
	}
	const plain, bitmap = "does not allow embedding", "bitmaps"
	cases := []tc{
		{"installable", setFSType(0), ""},
		{"reserved-bit-0", setFSType(0x0001), ""},
		{"restricted", setFSType(0x0002), plain},
		{"restricted-and-bit-0", setFSType(0x0003), plain},
		{"preview-and-print", setFSType(0x0004), ""},
		{"restricted-and-preview", setFSType(0x0006), ""},
		{"editable", setFSType(0x0008), ""},
		{"restricted-and-editable", setFSType(0x000A), ""},
		{"preview-and-editable", setFSType(0x000C), ""},
		{"no-subsetting", setFSType(0x0100), ""}, // embedded whole
		{"restricted-no-subsetting", setFSType(0x0102), plain},
		{"preview-no-subsetting", setFSType(0x0104), ""},
		{"bitmap-only", setFSType(0x0200), bitmap},
		{"editable-bitmap-only", setFSType(0x0208), bitmap},
		{"no-subsetting-bitmap-only", setFSType(0x0300), bitmap},
		// Renamed in place, which keeps the directory sorted.
		{"no-OS/2", func(rec, _ []byte) { rec[3] = '3' }, ""},
		// Too short to hold fsType, though the bytes that follow in the
		// file say restricted.
		{"short-OS/2", func(rec, file []byte) {
			setFSType(0x0002)(rec, file)
			binary.BigEndian.PutUint32(rec[12:], 9)
		}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var buf bytes.Buffer
			w := NewWriter(&buf, nil)
			p := w.NewPage(A4)
			f, err := w.LoadFont(patchOS2(t, font, c.edit))
			switch {
			case c.refused == "":
				if err != nil {
					t.Fatalf("LoadFont: %v, want the font", err)
				}
				p.Text(f, 12, 10, 20, "Hello")
			case !errors.Is(err, ErrNotEmbeddable):
				t.Fatalf("LoadFont: %v, want ErrNotEmbeddable", err)
			case !strings.Contains(err.Error(), c.refused):
				t.Errorf("LoadFont: %q does not say %q", err, c.refused)
			}
			if err := w.Close(); err != nil {
				t.Errorf("Close: %v", err)
			}
		})
	}
}

// The license counts also for a font that could not be embedded anyway.
func TestLoadFontFSTypeCFF2(t *testing.T) {
	b, err := os.ReadFile("../../font/sfnt/testdata/cff2-vf.otf")
	if err != nil {
		t.Fatal(err)
	}
	w := NewWriter(&bytes.Buffer{}, nil)
	if _, err := w.LoadFont(patchOS2(t, b, setFSType(0x0002))); !errors.Is(err, ErrNotEmbeddable) {
		t.Errorf("LoadFont: %v, want ErrNotEmbeddable", err)
	}
}

// A font that forbids subsetting is embedded with all its glyphs, and its
// text stays text (#301).
func TestEmbedWhole(t *testing.T) {
	b := patchOS2(t, mustReadFile(t, "../../font/sfnt/testdata/dejavu-subset.ttf"), setFSType(0x0100))
	sf, err := sfnt.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	w := NewWriter(&buf, nil)
	f, err := w.AddFont(sf)
	if err != nil {
		t.Fatal(err)
	}
	const text = "Hello, World"
	w.NewPage(A4).Text(f, 12, 10, 20, text)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := Open(bytes.NewReader(buf.Bytes()), int64(buf.Len()), nil)
	if err != nil {
		t.Fatal(err)
	}
	pg, err := r.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := pg.Text(); err != nil || strings.TrimSpace(got) != text {
		t.Errorf("page text %q, %v, want %q", got, err, text)
	}
	res := r.Resolve(pg.Dict["Resources"]).(Dict)
	font := r.Resolve(r.Resolve(res["Font"]).(Dict)["F0"]).(Dict)
	cid := r.Resolve(r.Resolve(font["DescendantFonts"]).(Array)[0]).(Dict)
	if name := cid["BaseFont"].(Name); strings.Contains(string(name), "+") {
		t.Errorf("BaseFont %q says the font is a subset", name)
	}
	read := func(o Object) []byte {
		t.Helper()
		data, err := r.ReadStream(r.Resolve(o).(*Stream))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	whole, err := sfnt.Parse(read(r.Resolve(cid["FontDescriptor"]).(Dict)["FontFile2"]))
	if err != nil {
		t.Fatal(err)
	}
	if whole.NumGlyphs() != sf.NumGlyphs() {
		t.Errorf("%d glyphs embedded, the font has %d", whole.NumGlyphs(), sf.NumGlyphs())
	}
	for _, tag := range []string{"glyf", "loca", "hmtx", "cmap", "OS/2"} {
		if !bytes.Equal(whole.Table(tag), sf.Table(tag)) {
			t.Errorf("table %s differs from the font's", tag)
		}
	}
	// Codes are numbered in order of use; the map leads to the glyphs.
	m := read(cid["CIDToGIDMap"])
	for i, ch := range "Helo, Wrd" {
		code := i + 1 // 0 is .notdef
		if got := sfnt.GlyphID(binary.BigEndian.Uint16(m[2*code:])); got != sf.GlyphIndex(ch) {
			t.Errorf("code %d maps to glyph %d, want %q's %d", code, got, ch, sf.GlyphIndex(ch))
		}
	}
}

// With CFF outlines, or as an instance of a variable font, a font that
// forbids subsetting cannot be embedded whole, and is refused.
func TestEmbedWholeRefused(t *testing.T) {
	for _, tc := range []struct {
		file string
		axes map[string]float64
	}{
		{file: "inter-subset.otf"},
		{file: "cff2-vf.otf"},
		{file: "notosansmono-vf-subset.ttf", axes: map[string]float64{"wght": 700}},
	} {
		sf, err := sfnt.Parse(patchOS2(t, mustReadFile(t, "../../font/sfnt/testdata/"+tc.file), setFSType(0x0100)))
		if err != nil {
			t.Fatal(err)
		}
		if tc.axes != nil {
			sf = sf.Instance(tc.axes)
		}
		w := NewWriter(&bytes.Buffer{}, nil)
		if _, err := w.AddFont(sf); !errors.Is(err, ErrNotEmbeddable) || !strings.Contains(err.Error(), "subsetting") {
			t.Errorf("%s: AddFont: %v, want ErrNotEmbeddable for subsetting", tc.file, err)
		}
	}
}

// A directory can name the same bytes under many tags, which made a font
// program many times the size of the file (4 MiB made 212 MiB).
func TestWholeFontTooLarge(t *testing.T) {
	font, err := os.ReadFile("../../font/sfnt/testdata/dejavu-subset.ttf")
	if err != nil {
		t.Fatal(err)
	}
	src, err := sfnt.Parse(patchOS2(t, font, setFSType(0x0100)))
	if err != nil {
		t.Fatal(err)
	}
	// The font's own tables, then every other one naming the same 4 MiB.
	var own, shared []string
	for _, name := range wholeTables {
		if src.HasTable(name) {
			own = append(own, name)
		} else {
			shared = append(shared, name)
		}
	}
	const big = 4 << 20
	be := binary.BigEndian
	n := len(own) + len(shared)
	b := make([]byte, 12+16*n)
	be.PutUint32(b, 0x00010000)
	be.PutUint16(b[4:], uint16(n))
	rec := func(i int, name string, off, size int) {
		r := b[12+16*i:]
		copy(r, name)
		be.PutUint32(r[8:], uint32(off))
		be.PutUint32(r[12:], uint32(size))
	}
	for i, name := range own {
		rec(i, name, len(b), len(src.Table(name)))
		b = append(b, src.Table(name)...)
		for len(b)%4 != 0 {
			b = append(b, 0)
		}
	}
	for i, name := range shared {
		rec(len(own)+i, name, len(b), big)
	}
	b = append(b, make([]byte, big)...)
	w := NewWriter(&bytes.Buffer{}, nil)
	if _, err := w.LoadFont(b); !errors.Is(err, ErrNotEmbeddable) {
		t.Errorf("LoadFont: %v, want ErrNotEmbeddable", err)
	}
}

// A font embedded whole is not written when no page draws with it, and two
// Fonts of one font file share it.
func TestWholeFontOnce(t *testing.T) {
	font, err := os.ReadFile("../../font/sfnt/testdata/dejavu-subset.ttf")
	if err != nil {
		t.Fatal(err)
	}
	sf, err := sfnt.Parse(patchOS2(t, font, setFSType(0x0100)))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ fonts, drawn, files int }{{1, 0, 0}, {2, 1, 1}, {2, 2, 1}} {
		var buf bytes.Buffer
		w := NewWriter(&buf, nil)
		p := w.NewPage(A4)
		for i := range c.fonts {
			f, err := w.AddFont(sf)
			if err != nil {
				t.Fatal(err)
			}
			if i < c.drawn {
				p.Text(f, 12, 10, 40+40*float64(i), "a")
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if n := bytes.Count(buf.Bytes(), []byte("/Length1 ")); n != c.files {
			t.Errorf("%d fonts, %d drawn: %d font files, want %d", c.fonts, c.drawn, n, c.files)
		}
		r := openBytes(t, buf.Bytes())
		if txt, err := r.Text(); err != nil || strings.Count(txt, "a") != c.drawn {
			t.Errorf("%d fonts, %d drawn: text %q, %v", c.fonts, c.drawn, txt, err)
		}
	}
}
