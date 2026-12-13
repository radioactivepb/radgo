package color

import (
	"bufio"
	"hash/crc32"
	stdcolor "image/color"
	"os"
	"strconv"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/font/sfnt"
)

func loadTestFont(t testing.TB) *Font {
	t.Helper()
	b, err := os.ReadFile("testdata/colr.ttf")
	if err != nil {
		t.Fatal(err)
	}
	sf, err := sfnt.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return New(sf)
}

// TestPaintGolden compares paint calls with HarfBuzz's for every glyph of
// testdata/colr.ttf (see testdata/gen.py).
func TestPaintGolden(t *testing.T) {
	f := loadTestFont(t)
	fh, err := os.Open("testdata/paint.golden.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Close()
	sc := bufio.NewScanner(fh)
	n := 0
	for sc.Scan() {
		head := strings.Fields(sc.Text())
		if len(head) != 6 || head[0] != "glyph" {
			continue
		}
		var want strings.Builder
		for sc.Scan() && sc.Text() != "" {
			want.WriteString(sc.Text())
			want.WriteByte('\n')
		}
		g, _ := strconv.Atoi(head[1])
		pal, _ := strconv.Atoi(head[3])
		slant, _ := strconv.ParseFloat(head[5], 32)
		opt := &PaintOptions{Palette: pal, Slant: float32(slant), Foreground: stdcolor.NRGBA{A: 255}}
		if got := paintTrace(f, sfnt.GlyphID(g), opt); got != want.String() {
			t.Errorf("glyph %d palette %d slant %v:\ngot\n%s\nwant\n%s", g, pal, slant, got, want.String())
		}
		n++
	}
	if n < 80 {
		t.Fatalf("only %d golden cases", n)
	}
}

// TestIllFormedLinear: a linear gradient with P1 at P0 is not painted
// (HarfBuzz main; older HarfBuzz painted it).
func TestIllFormedLinear(t *testing.T) {
	f := loadTestFont(t)
	got := paintTrace(f, 28, &PaintOptions{})
	if strings.Contains(got, "gradient") || !strings.Contains(got, "start clip glyph 1") {
		t.Errorf("got\n%s", got)
	}
}

// TestExtentsGolden compares colour glyph extents with HarfBuzz's.
func TestExtentsGolden(t *testing.T) {
	f := loadTestFont(t)
	b, err := os.ReadFile("testdata/extents.golden.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var v [5]int
		for i, s := range strings.Fields(line) {
			v[i], _ = strconv.Atoi(s)
		}
		want := Extents{int32(v[1]), int32(v[2]), int32(v[3]), int32(v[4])}
		got, ok := f.Extents(sfnt.GlyphID(v[0]), nil)
		if !ok || got != want {
			t.Errorf("glyph %d: got %v %v, want %v", v[0], got, ok, want)
		}
	}
}

// TestBitmapGolden compares sbix PNG lookup and extents with HarfBuzz's
// for testdata/bitmap.ttf, a font without outlines.
func TestBitmapGolden(t *testing.T) {
	b, err := os.ReadFile("testdata/bitmap.ttf")
	if err != nil {
		t.Fatal(err)
	}
	sf, err := sfnt.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if sf.HasOutlines() {
		t.Error("HasOutlines true for an sbix-only font")
	}
	f := New(sf)
	if !f.HasBitmaps() {
		t.Error("HasBitmaps false")
	}
	gold, err := os.ReadFile("testdata/bitmap.golden.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(gold)), "\n") {
		var v [8]uint64
		for i, s := range strings.Fields(line) {
			x, _ := strconv.ParseInt(s, 10, 64)
			v[i] = uint64(x)
		}
		ppem, g := int(v[0]), sfnt.GlyphID(v[1])
		png := f.PNG(g, ppem)
		if len(png) != int(v[2]) || uint64(crc32.ChecksumIEEE(png)) != v[7] {
			t.Errorf("ppem %d glyph %d: PNG of %d bytes, want %d", ppem, g, len(png), v[2])
		}
		want := Extents{int32(v[3]), int32(v[4]), int32(v[5]), int32(v[6])}
		got, _ := f.Extents(g, &PaintOptions{PPEM: ppem})
		if got != want {
			t.Errorf("ppem %d glyph %d: extents %v, want %v", ppem, g, got, want)
		}
		var tr tracePainter
		painted := f.Paint(g, &tr, &PaintOptions{PPEM: ppem})
		if painted != (v[2] > 0) || (painted && !strings.HasPrefix(tr.b.String(), "image type png ")) {
			t.Errorf("ppem %d glyph %d: Paint %v: %s", ppem, g, painted, tr.b.String())
		}
	}
}

func TestPalettes(t *testing.T) {
	f := loadTestFont(t)
	if f.NumPalettes() != 2 || f.NumPaletteEntries() != 4 {
		t.Fatalf("%d palettes of %d", f.NumPalettes(), f.NumPaletteEntries())
	}
	if got := f.Palette(1)[1]; got != (stdcolor.NRGBA{204, 153, 102, 64}) {
		t.Errorf("palette 1 entry 1 = %v", got)
	}
	if f.Palette(2) != nil {
		t.Error("palette 2 exists")
	}
	if f.PaletteFlags(0) != UsableWithLightBackground || f.PaletteFlags(1) != UsableWithDarkBackground {
		t.Errorf("flags %v %v", f.PaletteFlags(0), f.PaletteFlags(1))
	}
	if id := f.PaletteName(0); id == 0xFFFF || f.sf.Name(id) != "Light" {
		t.Errorf("palette 0 name %d", id)
	}
	if f.PaletteName(1) != 0xFFFF || f.PaletteEntryName(0) != 0xFFFF {
		t.Error("unexpected labels")
	}
	if id := f.PaletteEntryName(1); f.sf.Name(id) != "Accent" {
		t.Errorf("entry 1 name %d", id)
	}
	if v, ok := f.HasCOLR(); !ok || v != 1 {
		t.Errorf("HasCOLR %d %v", v, ok)
	}
	want := []Layer{{1, 0}, {2, 1}, {3, 2}}
	got := f.Layers(5)
	if len(got) != len(want) {
		t.Fatalf("layers %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("layer %d = %v, want %v", i, got[i], want[i])
		}
	}
	if f.Layers(6) != nil || !f.IsColorGlyph(6) || f.IsColorGlyph(1) {
		t.Error("glyph kinds")
	}
}

// TestCustomColor overrides palette entries.
func TestCustomColor(t *testing.T) {
	f := loadTestFont(t)
	opt := &PaintOptions{CustomColor: func(i int) (stdcolor.NRGBA, bool) {
		return stdcolor.NRGBA{1, 2, 3, 200}, i == 1
	}}
	got := paintTrace(f, 5, opt)
	want := "fill glyph 1 solid 255 0 0 255\nfill glyph 2 solid 1 2 3 200\nfill glyph 3 solid 0 0 255 255\n"
	if got != want {
		t.Errorf("got\n%s", got)
	}
}
