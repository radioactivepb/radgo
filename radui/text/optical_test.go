package text

import (
	"encoding/binary"
	"encoding/csv"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/font/sysfont"
)

// sfTrak is a trak table like San Francisco's, for these sizes and values,
// after a track that is not the normal one.
func sfTrak(sizes, values []int) []byte {
	be := binary.BigEndian
	n := len(sizes)
	b := be.AppendUint32(nil, 0x10000)
	b = append(b, 0, 0, 0, 12, 0, 0, 0, 0)
	b = be.AppendUint16(b, 2)
	b = be.AppendUint16(b, uint16(n))
	b = be.AppendUint32(b, 36)
	at := 36 + 4*n
	b = be.AppendUint32(b, 0xffff0000) // track -1
	b = be.AppendUint32(b, uint32(at))
	b = be.AppendUint32(b, 0)
	b = be.AppendUint32(b, uint32(at+2*n))
	for _, s := range sizes {
		b = be.AppendUint32(b, uint32(s)<<16)
	}
	for range sizes {
		b = be.AppendUint16(b, 0x7000)
	}
	for _, v := range values {
		b = be.AppendUint16(b, uint16(int16(v)))
	}
	return b
}

// withTable returns font with the table tag added.
func withTable(font []byte, tag string, data []byte) []byte {
	be := binary.BigEndian
	n := int(be.Uint16(font[4:]))
	out := append([]byte(nil), font[:12]...)
	be.PutUint16(out[4:], uint16(n+1))
	recs := make([]string, 0, n+1)
	for i := range n {
		r := slices.Clone(font[12+16*i : 28+16*i])
		be.PutUint32(r[8:], be.Uint32(r[8:])+16)
		recs = append(recs, string(r))
	}
	r := append([]byte(tag), 0, 0, 0, 0)
	pad := (4 - len(font)%4) % 4
	r = be.AppendUint32(r, uint32(len(font)+pad+16))
	r = be.AppendUint32(r, uint32(len(data)))
	recs = append(recs, string(r))
	slices.Sort(recs)
	for _, r := range recs {
		out = append(out, r...)
	}
	out = append(out, font[12+16*n:]...)
	return append(append(out, make([]byte, pad)...), data...)
}

// macCatalog is a Catalog with a stand-in for San Francisco: a variable
// font whose wdth axis, from 62.5 to 100, is called opsz.
func macCatalog(t *testing.T) *Catalog {
	t.Helper()
	b, err := os.ReadFile("testdata/notosansmono-vf-subset.ttf")
	if err != nil {
		t.Fatal(err)
	}
	b = []byte(strings.ReplaceAll(string(b), "wdth", "opsz"))
	b = withTable(b, "trak", sfTrak([]int{6, 12, 13}, []int{100, 0, -10}))
	dir := t.TempDir()
	old := macFontDir
	macFontDir = dir
	t.Cleanup(func() { macFontDir = old })
	c := testCatalog(t, "dejavu.ttf")
	for _, name := range []string{"SFNS.ttf", "Other.ttf"} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
		c.all = append(c.all, sysfont.Scan(dir)...)
	}
	return c
}

func TestSystemFontBySize(t *testing.T) {
	c := macCatalog(t)
	fonts, err := c.UI(400)
	if err != nil {
		t.Fatal(err)
	}
	if !fonts[0].sized || len(fonts) < 2 || fonts[1].sized {
		t.Fatalf("UI: %d fonts, the first sized %v", len(fonts), fonts[0].sized)
	}
	bold, err := c.UI(700)
	if err != nil {
		t.Fatal(err)
	}
	shape := func(size float64, f *Font) Glyph { return NewFace(size, f).Shape("a", false).Glyphs[0] }
	a, b := shape(12, fonts[0]), shape(80, fonts[0])
	if a.Font == b.Font || a.Font != shape(13, fonts[0]).Font {
		t.Error("12 and 13 are below the axis and want one font, 80 another")
	}
	want := fonts[0].Instance(map[string]float64{"wght": 400, "opsz": 80})
	if b.Font != want {
		t.Error("80 is not drawn at the optical size 80")
	}
	if g := shape(80, bold[0]); g.Font != fonts[0].Instance(map[string]float64{"wght": 700, "opsz": 80}) {
		t.Error("the bold font at 80 lost its weight or its size")
	}
	if own := fonts[0].Instance(map[string]float64{"opsz": 70}); shape(80, own).Font != own {
		t.Error("a size the app chose was changed")
	}
	// Also where it is the axis's default, and without changing the font of
	// the theme, whatever came first.
	own := fonts[0].Instance(map[string]float64{"wght": 700, "opsz": 100})
	if shape(80, own).Font != own || shape(80, bold[0]).Font == own {
		t.Error("the default optical size, chosen by the app, was changed")
	}
	if again, err := c.UI(700); err != nil || again[0] != bold[0] {
		t.Errorf("UI(700) is another font than before, %v", err)
	}
	if own := fonts[0].Instance(map[string]float64{"opsz": 100}); shape(80, own).Font != own {
		t.Error("the default instance at an optical size chosen by the app was changed")
	}
	// The advances: the font's own, and the track's.
	for size, track := range map[float64]float64{4: 100, 6: 100, 9: 50, 12: 0, 12.5: -5, 13: -10, 40: -10} {
		g := shape(size, fonts[0])
		adv, _ := g.Font.Sfnt().GlyphAdvance(g.ID)
		if want := (float64(adv) + track) * size / g.Font.data().upem; math.Abs(g.Advance-want) > 1e-9 {
			t.Errorf("size %v: advance %v, want %v", size, g.Advance, want)
		}
	}
	// A font of another name is as its file is, in all of this.
	other, err := c.open(filepath.Join(macFontDir, "Other.ttf"), 0, 400)
	if err != nil {
		t.Fatal(err)
	}
	if g := shape(6, other); g.Font != other || other.tracking(6) != 0 {
		t.Error("another font was fitted to its size")
	}
	// Wrapping measures the same widths as drawing.
	face := NewFace(6, fonts...)
	s := strings.Repeat("aa ", 40)
	l := face.Layout(s, Options{MaxWidth: 100})
	for _, ln := range l.Lines {
		if ln.Width > 100 {
			t.Errorf("a line is %v wide, want 100 at most", ln.Width)
		}
	}
}

func TestCatalogFamily(t *testing.T) {
	c := macCatalog(t)
	fonts, err := c.Family("DejaVu Sans", 400, false)
	if err != nil || fonts[0].Family() != "DejaVu Sans" {
		t.Errorf("DejaVu Sans: %v, %v", fonts, err)
	}
	if _, err := c.Family("No Such Font", 400, false); err == nil {
		t.Error("a family that is not installed gave no error")
	}
}

func TestParseTrakDamaged(t *testing.T) {
	good := sfTrak([]int{6, 12}, []int{5, 6})
	if got := parseTrak(good); len(got) != 2 || got[1] != [2]float64{12, 6} {
		t.Fatalf("%v", got)
	}
	for i := range good {
		parseTrak(good[:i]) // must not panic
		for _, v := range []byte{0, 1, 0x7f, 0xff} {
			b := slices.Clone(good)
			b[i] = v
			parseTrak(b)
		}
	}
	if parseTrak(sfTrak([]int{12, 6}, []int{5, 6})) != nil {
		t.Error("sizes that do not ascend were taken")
	}
}

// The widths of San Francisco are those of AppKit's text. The numbers are
// CoreText's on macOS 27 (testdata/sf-widths.csv).
func TestSanFranciscoWidths(t *testing.T) {
	c := ScanFonts()
	if !slices.ContainsFunc(c.all, func(f sysfont.Font) bool { return f.Path == filepath.Join(macFontDir, "SFNS.ttf") }) {
		t.Skip("no San Francisco here")
	}
	f, err := os.Open("testdata/sf-widths.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows[1:] {
		weight, _ := strconv.Atoi(r[0])
		num := func(i int) float64 {
			v, err := strconv.ParseFloat(r[i], 64)
			if err != nil {
				t.Fatal(err)
			}
			return v
		}
		fonts, err := c.UI(weight)
		if err != nil {
			t.Fatal(err)
		}
		face := NewFace(num(1), fonts...)
		m := face.Metrics()
		got := [3]float64{face.Advance("The quick brown fox jumps over 0123456789"), m.Ascent, m.Descent}
		for i, what := range []string{"width", "ascent", "descent"} {
			// Another version of the font may differ a little.
			if want := num(i + 2); math.Abs(got[i]-want) > 0.005*want {
				t.Errorf("weight %d, size %v: %s %.3f, want %.3f", weight, face.Size, what, got[i], want)
			}
		}
	}
}

// A file whose outlines cannot be read is not the UI font: the text would
// be blank (#227).
func TestSystemFontWithoutOutlines(t *testing.T) {
	c := macCatalog(t)
	p := filepath.Join(macFontDir, "SFNS.ttf")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	be := binary.BigEndian
	for i := range int(be.Uint16(b[4:])) {
		if rec := b[12+16*i:]; string(rec[:4]) == "loca" {
			clear(b[be.Uint32(rec[8:]):][:be.Uint32(rec[12:])])
		}
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	fonts, err := c.UI(400)
	if err != nil {
		t.Fatal(err)
	}
	if fonts[0].sized {
		t.Error("a font without outlines draws the UI")
	}
}
