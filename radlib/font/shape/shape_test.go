package shape

import (
	"bufio"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
)

func loadTestFont(t testing.TB) *Font {
	t.Helper()
	return loadFontFile(t, "testdata/dejavu-shape.ttf")
}

func loadFontFile(t testing.TB, name string) *Font {
	t.Helper()
	bs, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	sf, err := sfnt.Parse(bs)
	if err != nil {
		t.Fatal(err)
	}
	return NewFont(sf)
}

func formatGlyphs(gs []Glyph) string {
	var sb strings.Builder
	for i, g := range gs {
		if i > 0 {
			sb.WriteByte('|')
		}
		fmt.Fprintf(&sb, "%d=%d@%d,%d+%d,%d", g.ID, g.Cluster, g.XOffset, g.YOffset, g.XAdvance, g.YAdvance)
	}
	return sb.String()
}

// TestGolden compares against HarfBuzz output recorded by testdata/gen.py.
func TestGolden(t *testing.T) {
	runGolden(t, loadTestFont(t), "testdata/shape.golden.txt")
}

// TestGoldenCalt compares code ligatures (JetBrains Mono's calt: chained
// contextual substitutions over spacer glyphs, as Fira Code-style fonts
// do for "->", "!=" and "===") against HarfBuzz output recorded by
// testdata/gencalt.py.
func TestGoldenCalt(t *testing.T) {
	runGolden(t, loadFontFile(t, "testdata/jbmono-calt.ttf"), "testdata/calt.golden.txt")
}

// TestGoldenVerticalMarks compares fallback marks in vertical text with
// HarfBuzz 15.2.0 (issue #86). HarfBuzz up to 15.1 left out the base's x
// offset and put these marks beside their base; harfbuzz commit 641971dd
// corrected it.
func TestGoldenVerticalMarks(t *testing.T) {
	runGolden(t, loadFontFile(t, "testdata/morx.ttf"), "testdata/vertical-marks.golden.txt")
}

func runGolden(t *testing.T, f *Font, golden string) {
	t.Helper()
	fh, err := os.Open(golden)
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Close()
	sc := bufio.NewScanner(fh)
	n := 0
	for sc.Scan() {
		parts := strings.Split(sc.Text(), "\t")
		if len(parts) != 3 {
			t.Fatalf("bad golden line %q", sc.Text())
		}
		opt := &Options{}
		for _, o := range strings.Fields(parts[0]) {
			k, v, _ := strings.Cut(o, "=")
			switch k {
			case "dir":
				opt.Direction = map[string]Direction{"ltr": LTR, "rtl": RTL, "ttb": TTB, "btt": BTT}[v]
			case "script":
				opt.Script = v
			case "lang":
				opt.Language = v
			default:
				for _, s := range strings.Split(o, ",") {
					feat, err := ParseFeature(s)
					if err != nil {
						t.Fatal(err)
					}
					opt.Features = append(opt.Features, feat)
				}
			}
		}
		var text []rune
		for _, h := range strings.Fields(parts[1]) {
			v, err := strconv.ParseUint(h, 16, 32)
			if err != nil {
				t.Fatal(err)
			}
			text = append(text, rune(v))
		}
		if got := formatGlyphs(Shape(f, text, opt)); got != parts[2] {
			t.Errorf("%q %q:\n got  %s\n want %s", parts[0], string(text), got, parts[2])
		}
		n++
	}
	if n == 0 {
		t.Fatal("no golden cases")
	}
}

func TestShapeStringClusters(t *testing.T) {
	f := loadTestFont(t)
	s := "aé\u0301bسلام"
	runes := Shape(f, []rune(s), nil)
	bytes := ShapeString(f, s, nil)
	if len(runes) != len(bytes) {
		t.Fatalf("got %d and %d glyphs", len(runes), len(bytes))
	}
	offsets := []int{}
	for i := range s {
		offsets = append(offsets, i)
	}
	for i := range runes {
		if want := offsets[runes[i].Cluster]; bytes[i].Cluster != want {
			t.Errorf("glyph %d: byte cluster %d, want %d", i, bytes[i].Cluster, want)
		}
		if bytes[i].ID != runes[i].ID {
			t.Errorf("glyph %d differs", i)
		}
	}
	if got := ShapeString(f, "", nil); len(got) != 0 {
		t.Errorf("empty input gave %v", got)
	}
}

func TestParseFeature(t *testing.T) {
	for _, c := range []struct {
		in   string
		want Feature
	}{
		{"kern", Feature{"kern", 1, 0, 0}},
		{"+kern", Feature{"kern", 1, 0, 0}},
		{"-liga", Feature{"liga", 0, 0, 0}},
		{"aalt=2", Feature{"aalt", 2, 0, 0}},
		{"kern[3:5]", Feature{"kern", 1, 3, 5}},
		{"kern[3]", Feature{"kern", 1, 3, 4}},
		{"ss01[:5]=0", Feature{"ss01", 0, 0, 5}},
		{"cv01", Feature{"cv01", 1, 0, 0}},
	} {
		got, err := ParseFeature(c.in)
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		if got.Tag != c.want.Tag || got.Value != c.want.Value || got.Start != c.want.Start || (c.want.End != 0 && got.End != c.want.End) {
			t.Errorf("%q: got %+v, want %+v", c.in, got, c.want)
		}
	}
	for _, bad := range []string{"", "-", "toolongtag", "kern[", "kern=x"} {
		if _, err := ParseFeature(bad); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
}

// FuzzShape checks that hostile text never panics and that every glyph
// points at a valid cluster.
func FuzzShape(f *testing.F) {
	font := loadTestFont(f)
	for _, s := range []string{"office", "سلام", "שָׁלוֹם", "e\u0301\u0302", "ຄຳ", "\u200d\u200c\u0301", "क्षि", "ក្រុម", "ကြွ", "ᬓ᭄ᬱ"} {
		f.Add(s, uint8(0))
	}
	f.Fuzz(func(t *testing.T, s string, flags uint8) {
		if !utf8.ValidString(s) || len(s) > 4096 {
			return
		}
		opt := &Options{Direction: Direction(flags & 7), ClusterLevel: int(flags>>3) % 3}
		if !opt.Direction.valid() {
			opt.Direction = 0
		}
		for _, g := range ShapeString(font, s, opt) {
			if g.Cluster < 0 || g.Cluster > len(s) {
				t.Fatalf("cluster %d out of range for %q", g.Cluster, s)
			}
		}
	})
}

// FuzzFont shapes fixed text with corrupted fonts: layout tables come from
// untrusted files.
func FuzzFont(f *testing.F) {
	seed, err := os.ReadFile("testdata/dejavu-shape.ttf")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(seed)
	texts := []string{"office AV", "سلام لا مَرْ", "שָׁלוֹם", "ẹ́ ຄຳ ߒߞߏ", "ក្រុម េ"}
	f.Fuzz(func(t *testing.T, data []byte) {
		sf, err := sfnt.Parse(data)
		if err != nil {
			return
		}
		font := NewFont(sf)
		for _, s := range texts {
			ShapeString(font, s, nil)
			ShapeString(font, s, &Options{Direction: TTB})
		}
	})
}

// TestConcurrentShape shapes from several goroutines at once: fonts are
// shared, and their caches and the buffer pool must not mix results.
func TestConcurrentShape(t *testing.T) {
	f := loadTestFont(t)
	texts := []string{"office affluent", "سلام عليكم", "שָׁלוֹם", "ក្រុម", "AVATAR To Wa", "ຄຳ ẹ́"}
	want := make([][]Glyph, len(texts))
	for i, s := range texts {
		want[i] = ShapeString(f, s, nil)
	}
	var wg sync.WaitGroup
	errs := make(chan string, 8)
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for n := 0; n < 300; n++ {
				i := (g + n) % len(texts)
				if got := ShapeString(f, texts[i], nil); !slices.Equal(got, want[i]) {
					errs <- texts[i]
					return
				}
			}
		}(g)
	}
	wg.Wait()
	close(errs)
	for s := range errs {
		t.Errorf("concurrent shaping of %q differs", s)
	}
}

func TestOptionsWorkLeft(t *testing.T) {
	f := loadTestFont(t)
	text := []rune("office لا")
	want := Shape(f, text, nil)
	work := 1 << 20
	if got := Shape(f, text, &Options{WorkLeft: &work}); !slices.Equal(got, want) {
		t.Errorf("with work to spare: %v, want %v", got, want)
	}
	used := 1<<20 - work
	if used < len(want) || used > 1000*len(text) {
		t.Errorf("%d work for %d characters", used, len(text))
	}
	for _, left := range []int{0, 1, -5} {
		work = left
		if got := Shape(f, text, &Options{WorkLeft: &work}); len(got) == 0 {
			t.Errorf("work %d: no glyphs", left)
		}
		if work != 0 {
			t.Errorf("work %d: %d left", left, work)
		}
	}
}
