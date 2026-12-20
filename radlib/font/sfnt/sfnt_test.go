package sfnt

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"unicode/utf8"
)

type goldenGlyph struct {
	Adv    int       `json:"adv"`
	LSB    int       `json:"lsb"`
	Area   float64   `json:"area"`
	Bounds []float64 `json:"bounds"`
}

type golden struct {
	UnitsPerEm int            `json:"unitsPerEm"`
	NumGlyphs  int            `json:"numGlyphs"`
	Ascent     int            `json:"ascent"`
	Descent    int            `json:"descent"`
	LineGap    int            `json:"lineGap"`
	UseTypo    bool           `json:"useTypo"`
	Typo       [3]int         `json:"typo"`
	XHeight    int            `json:"xHeight"`
	CapHeight  int            `json:"capHeight"`
	Weight     int            `json:"weight"`
	Family     string         `json:"family"`
	Cmap       map[string]int `json:"cmap"`
	Glyphs     []goldenGlyph  `json:"glyphs"`
	Kern       map[string]int `json:"kern"`
}

var goldenCases = []struct {
	font, golden string
	index        int
	cff          bool
}{
	{"dejavu-subset.ttf", "dejavu-subset.golden.json", 0, false},
	{"dejavu-kern.ttf", "dejavu-kern.golden.json", 0, false},
	{"inter-subset.otf", "inter-subset.golden.json", 0, true},
	{"cantarell-subset.otf", "cantarell-subset.golden.json", 0, true},
	{"pair.ttc", "pair-1.golden.json", 1, true},
}

// kernChars mirrors KERN_CHARS in testdata/gen_golden.py.
const kernChars = ",.ATVWYaelory"

func loadFont(t testing.TB, name string, index int) *Font {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	c, err := ParseCollection(b)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	f, err := c.Font(index)
	if err != nil {
		t.Fatalf("%s[%d]: %v", name, index, err)
	}
	return f
}

func TestGolden(t *testing.T) {
	for _, tc := range goldenCases {
		t.Run(tc.golden, func(t *testing.T) {
			b, err := os.ReadFile(filepath.Join("testdata", tc.golden))
			if err != nil {
				t.Fatal(err)
			}
			var g golden
			if err := json.Unmarshal(b, &g); err != nil {
				t.Fatal(err)
			}
			f := loadFont(t, tc.font, tc.index)
			if f.IsCFF() != tc.cff {
				t.Errorf("IsCFF = %v, want %v", f.IsCFF(), tc.cff)
			}
			if f.UnitsPerEm() != g.UnitsPerEm || f.NumGlyphs() != g.NumGlyphs {
				t.Errorf("upem/glyphs = %d/%d, want %d/%d", f.UnitsPerEm(), f.NumGlyphs(), g.UnitsPerEm, g.NumGlyphs)
			}
			m := f.Metrics()
			want := [3]int{g.Ascent, g.Descent, g.LineGap}
			if g.UseTypo {
				want = g.Typo
			}
			if got := [3]int{m.Ascent, m.Descent, m.LineGap}; got != want {
				t.Errorf("metrics = %v, want %v", got, want)
			}
			if m.XHeight != g.XHeight || m.CapHeight != g.CapHeight {
				t.Errorf("x/cap height = %d/%d, want %d/%d", m.XHeight, m.CapHeight, g.XHeight, g.CapHeight)
			}
			if w := f.Style().Weight; w != g.Weight {
				t.Errorf("weight = %d, want %d", w, g.Weight)
			}
			if fam := f.Name(NameFamily); fam != g.Family {
				t.Errorf("family = %q, want %q", fam, g.Family)
			}
			for k, gid := range g.Cmap {
				cp, _ := strconv.Atoi(k)
				if got := f.GlyphIndex(rune(cp)); int(got) != gid {
					t.Errorf("GlyphIndex(%U) = %d, want %d", cp, got, gid)
				}
			}
			var o Outline
			sign := 0.0
			for gid, gg := range g.Glyphs {
				adv, lsb := f.GlyphAdvance(GlyphID(gid))
				if adv != gg.Adv || lsb != gg.LSB {
					t.Errorf("glyph %d: adv/lsb = %d/%d, want %d/%d", gid, adv, lsb, gg.Adv, gg.LSB)
				}
				o.Segments = o.Segments[:0]
				if err := f.LoadGlyph(GlyphID(gid), &o); err != nil {
					t.Errorf("glyph %d: %v", gid, err)
					continue
				}
				// AreaPen and Area may use opposite orientation conventions;
				// pick the sign from the first non-empty glyph and require
				// every other glyph to agree.
				a := float64(o.Area())
				if sign == 0 && gg.Area != 0 && a != 0 {
					sign = math.Copysign(1, a*gg.Area)
				}
				s := sign
				if s == 0 {
					s = 1
				}
				if d := math.Abs(a*s - gg.Area); d > 1e-4*math.Abs(gg.Area)+0.5 {
					t.Errorf("glyph %d: area = %.2f, want %.2f", gid, a*s, gg.Area)
				}
				x0, y0, x1, y1 := o.Bounds()
				if gg.Bounds == nil {
					if len(o.Segments) != 0 {
						t.Errorf("glyph %d: %d segments, want none", gid, len(o.Segments))
					}
					continue
				}
				got := []float64{float64(x0), float64(y0), float64(x1), float64(y1)}
				for i := range got {
					if math.Abs(got[i]-gg.Bounds[i]) > 0.01 {
						t.Errorf("glyph %d: bounds = %v, want %v", gid, got, gg.Bounds)
						break
					}
				}
			}
			for _, a := range kernChars {
				for _, b := range kernChars {
					ga, gb := f.GlyphIndex(a), f.GlyphIndex(b)
					if ga == 0 || gb == 0 {
						continue
					}
					want := g.Kern[string(a)+string(b)]
					if got := f.Kern(ga, gb); got != want {
						t.Errorf("Kern(%c%c) = %d, want %d", a, b, got, want)
					}
				}
			}
		})
	}
}

// Area must give the exact signed area of curves, not just of their control
// polygons.
func TestOutlineArea(t *testing.T) {
	// Parabola y = 1-x² from (-1,0) to (1,0) as a quad with control (0,2),
	// closed by the baseline: area 4/3, counterclockwise.
	o := Outline{}
	o.moveTo(Point{1, 0})
	o.quadTo(Point{0, 2}, Point{-1, 0})
	if a := o.Area(); math.Abs(float64(a)-4.0/3) > 1e-5 {
		t.Errorf("quad area = %v, want 4/3", a)
	}
	// The same parabola as a cubic (degree elevation).
	o = Outline{}
	o.moveTo(Point{1, 0})
	o.cubicTo(Point{1.0 / 3, 4.0 / 3}, Point{-1.0 / 3, 4.0 / 3}, Point{-1, 0})
	if a := o.Area(); math.Abs(float64(a)-4.0/3) > 1e-5 {
		t.Errorf("cubic area = %v, want 4/3", a)
	}
	// A unit square, clockwise.
	o = Outline{}
	o.moveTo(Point{0, 0})
	o.lineTo(Point{0, 1})
	o.lineTo(Point{1, 1})
	o.lineTo(Point{1, 0})
	if a := o.Area(); a != -1 {
		t.Errorf("square area = %v, want -1", a)
	}
}

func TestCollection(t *testing.T) {
	b, err := os.ReadFile("testdata/pair.ttc")
	if err != nil {
		t.Fatal(err)
	}
	if f, err := Parse(b); err != nil || f.IsCFF() {
		t.Errorf("Parse of a collection should give font 0: %v", err)
	}
	c, err := ParseCollection(b)
	if err != nil {
		t.Fatal(err)
	}
	if c.NumFonts() != 2 {
		t.Fatalf("NumFonts = %d", c.NumFonts())
	}
	f0, err := c.Font(0)
	if err != nil {
		t.Fatal(err)
	}
	if f0.IsCFF() || f0.Name(NameFamily) != "DejaVu Sans" {
		t.Errorf("font 0 = %q cff=%v", f0.Name(NameFamily), f0.IsCFF())
	}
	if _, err := c.Font(2); err == nil {
		t.Error("Font(2) succeeded")
	}
}

func TestErrors(t *testing.T) {
	if _, err := Parse([]byte("wOFF\x00\x01\x00\x00")); !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrNotSfnt) {
		t.Errorf("woff: %v", err)
	}
	if _, err := Parse([]byte("hello world")); !errors.Is(err, ErrNotSfnt) {
		t.Errorf("garbage: %v", err)
	}
	f := loadFont(t, "dejavu-subset.ttf", 0)
	var o Outline
	if err := f.LoadGlyph(GlyphID(f.NumGlyphs()), &o); !errors.Is(err, ErrNoGlyph) {
		t.Errorf("out of range glyph: %v", err)
	}
	if adv, _ := f.GlyphAdvance(GlyphID(f.NumGlyphs())); adv != 0 {
		t.Errorf("out of range advance = %d", adv)
	}
}

// exercise touches every public entry point; malformed input must not panic.
func exercise(b []byte) {
	for i := 0; i < 3; i++ {
		ReadInfo(bytes.NewReader(b), i)
	}
	c, err := ParseCollection(b)
	if err != nil {
		return
	}
	for i := 0; i < c.NumFonts() && i < 4; i++ {
		f, err := c.Font(i)
		if err != nil {
			continue
		}
		f.Metrics()
		f.Style()
		f.Name(NameFamily)
		var o Outline
		n := min(f.NumGlyphs(), 64)
		for g := 0; g < n; g++ {
			o.Segments = o.Segments[:0]
			f.LoadGlyph(GlyphID(g), &o)
			o.Area()
			o.Bounds()
			f.GlyphAdvance(GlyphID(g))
			f.Kern(GlyphID(g), GlyphID(n-1-g))
		}
		for _, r := range "AVTo€ﬁ\U0001F600" {
			f.GlyphIndex(r)
		}
		f.GlyphIndex(utf8.MaxRune)
	}
}

func TestTruncated(t *testing.T) {
	for _, tc := range goldenCases {
		b, err := os.ReadFile(filepath.Join("testdata", tc.font))
		if err != nil {
			t.Fatal(err)
		}
		step := max(1, len(b)/400)
		for n := 0; n < len(b); n += step {
			exercise(b[:n])
		}
	}
}

// TestCorrupt flips bytes throughout each font.
func TestCorrupt(t *testing.T) {
	for _, tc := range goldenCases {
		b, err := os.ReadFile(filepath.Join("testdata", tc.font))
		if err != nil {
			t.Fatal(err)
		}
		c := make([]byte, len(b))
		step := max(1, len(b)/300)
		for i := 0; i < len(b); i += step {
			copy(c, b)
			c[i] ^= 0xff
			if i+1 < len(c) {
				c[i+1] ^= 0x80
			}
			exercise(c)
		}
	}
}

// FuzzParse feeds mutated fonts through every entry point. The seeds are
// several KB, so keep minimization short or the fuzzer seems to stall:
//
//	go test -fuzz=FuzzParse -fuzzminimizetime=1s
func FuzzParse(f *testing.F) {
	for _, tc := range goldenCases {
		b, err := os.ReadFile(filepath.Join("testdata", tc.font))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) { exercise(b) })
}

func BenchmarkLoadGlyph(b *testing.B) {
	for _, name := range []string{"dejavu-subset.ttf", "cantarell-subset.otf"} {
		b.Run(name, func(b *testing.B) {
			f := loadFont(b, name, 0)
			var o Outline
			n := f.NumGlyphs()
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				o.Segments = o.Segments[:0]
				f.LoadGlyph(GlyphID(i%n), &o)
			}
		})
	}
}

func TestReadInfo(t *testing.T) {
	for _, tc := range goldenCases {
		b, err := os.ReadFile(filepath.Join("testdata", tc.font))
		if err != nil {
			t.Fatal(err)
		}
		info, n, err := ReadInfo(bytes.NewReader(b), tc.index)
		if err != nil {
			t.Fatalf("%s: %v", tc.font, err)
		}
		f := loadFont(t, tc.font, tc.index)
		want := f.Name(NameTypographicFamily)
		if want == "" {
			want = f.Name(NameFamily)
		}
		if info.Family != want || info.Style != f.Style() || info.CFF != f.IsCFF() || info.FullName != f.Name(NameFull) {
			t.Errorf("%s: info %+v", tc.font, info)
		}
		if wantN := map[bool]int{true: 2, false: 1}[tc.font == "pair.ttc"]; n != wantN {
			t.Errorf("%s: %d fonts", tc.font, n)
		}
	}
	if _, _, err := ReadInfo(bytes.NewReader([]byte("short")), 0); err == nil {
		t.Error("ReadInfo accepted garbage")
	}
}
