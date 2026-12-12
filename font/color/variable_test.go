package color

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	stdcolor "image/color"

	"git.radon.win/radon/radlib-go/font/sfnt"
)

// TestVariableGolden compares paint calls and extents at instances of
// variable COLR fonts with HarfBuzz's (testdata/gen_variable.py): every
// PaintVar* format, VarColorStop and ClipBox format 2, with and without a
// DeltaSetIndexMap.
func TestVariableGolden(t *testing.T) {
	if n := checkVariableGolden(t, "testdata/paint-variable.golden.txt", "testdata"); n < 200 {
		t.Fatalf("only %d golden cases", n)
	}
}

// TestHarfBuzzVariable compares with HarfBuzz at three instances of its
// test_glyphs-glyf_colr_1_variable.ttf (44 axes, 200 colour glyphs).
// The font is not copied here: set RADLIB_HB_API to a HarfBuzz
// checkout's test/api directory and RADLIB_HB_VF_GOLDEN to a file written
// by "python3 -I testdata/gen_variable.py $RADLIB_HB_API FILE".
func TestHarfBuzzVariable(t *testing.T) {
	dir, gold := os.Getenv("RADLIB_HB_API"), os.Getenv("RADLIB_HB_VF_GOLDEN")
	if dir == "" || gold == "" {
		t.Skip("RADLIB_HB_API or RADLIB_HB_VF_GOLDEN not set")
	}
	if n := checkVariableGolden(t, gold, filepath.Join(dir, "fonts")); n < 600 {
		t.Fatalf("only %d golden cases", n)
	}
}

// checkVariableGolden runs the cases of a gen_variable.py golden file,
// with fonts from dir, and returns how many there were.
func checkVariableGolden(t *testing.T, golden, dir string) int {
	fh, err := os.Open(golden)
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Close()
	fonts := map[string]*sfnt.Font{}
	sc := bufio.NewScanner(fh)
	sc.Buffer(nil, 1<<20)
	n := 0
	for sc.Scan() {
		// font F var V glyph G extents X Y W H
		head := strings.Fields(sc.Text())
		if len(head) != 11 || head[0] != "font" {
			continue
		}
		var want strings.Builder
		for sc.Scan() && sc.Text() != "" {
			want.WriteString(sc.Text())
			want.WriteByte('\n')
		}
		sf := fonts[head[1]]
		if sf == nil {
			b, err := os.ReadFile(filepath.Join(dir, head[1]))
			if err != nil {
				t.Fatal(err)
			}
			if sf, err = sfnt.Parse(b); err != nil {
				t.Fatal(err)
			}
			fonts[head[1]] = sf
		}
		var vs []sfnt.Variation
		if head[3] != "-" {
			for _, kv := range strings.Split(head[3], ",") {
				tag, val, _ := strings.Cut(kv, ":")
				x, err := strconv.ParseFloat(val, 64)
				if err != nil {
					t.Fatal(err)
				}
				vs = append(vs, sfnt.Variation{Tag: tag, Value: x})
			}
		}
		f := New(sf.Instance(vs...))
		g, _ := strconv.Atoi(head[5])
		name := head[1] + " " + head[3] + " glyph " + head[5]
		opt := &PaintOptions{Foreground: stdcolor.NRGBA{A: 255}}
		if got := paintTrace(f, sfnt.GlyphID(g), opt); got != want.String() {
			t.Errorf("%s:\ngot\n%s\nwant\n%s", name, got, want.String())
		}
		var e [4]int32
		for i := range e {
			v, _ := strconv.Atoi(head[7+i])
			e[i] = int32(v)
		}
		wantExt := Extents{e[0], e[1], e[2], e[3]}
		if got, ok := f.Extents(sfnt.GlyphID(g), nil); !ok || got != wantExt {
			t.Errorf("%s: extents %v %v, want %v", name, got, ok, wantExt)
		}
		n++
	}
	return n
}

// FuzzVariableCOLR fuzzes the COLR table of colrvar.ttf, which carries a
// DeltaSetIndexMap and an item variation store, painting and measuring
// every glyph at an instance where everything varies.
func FuzzVariableCOLR(f *testing.F) {
	b, err := os.ReadFile("testdata/colrvar.ttf")
	if err != nil {
		f.Fatal(err)
	}
	sf, err := sfnt.Parse(b)
	if err != nil {
		f.Fatal(err)
	}
	inst := sf.Instance(sfnt.Variation{Tag: "wght", Value: 650}, sfnt.Variation{Tag: "wdth", Value: 60})
	f.Add(sf.Table("COLR"))
	f.Fuzz(func(t *testing.T, colr []byte) {
		font := New(inst)
		font.colr = parseCOLR(colr)
		font.colr.setCoords([]int16{0x2800, -0x3333})
		for g := 0; g < inst.NumGlyphs()+2; g++ {
			c := &checkPainter{t: t}
			font.Paint(sfnt.GlyphID(g), c, nil)
			c.done()
			font.Extents(sfnt.GlyphID(g), nil)
		}
	})
}
