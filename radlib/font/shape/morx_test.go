package shape

import (
	"bufio"
	"encoding/hex"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestGoldenMorx compares random morx tables of every subtable type and
// lookup format against HarfBuzz output recorded by testdata/gen_morx.py.
// RADLIB_MORX_GOLDEN names another file made by it, for a longer run.
func TestGoldenMorx(t *testing.T) {
	name := os.Getenv("RADLIB_MORX_GOLDEN")
	if name == "" {
		name = "testdata/morx.golden.txt"
	}
	fh, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Close()
	sc := bufio.NewScanner(fh)
	sc.Buffer(nil, 1<<20)
	var f *Font
	seed, n, bad := "", 0, 0
	for sc.Scan() {
		if strings.HasPrefix(sc.Text(), "#") {
			continue
		}
		parts := strings.Split(sc.Text(), "\t")
		if len(parts) != 3 {
			t.Fatalf("bad golden line %q", sc.Text())
		}
		if parts[0] == "font" {
			raw, err := hex.DecodeString(parts[2])
			if err != nil {
				t.Fatal(err)
			}
			f = loadFontFile(t, "testdata/morx.ttf")
			f.morx = parseMorx(raw, f.SFNT().Table("feat"))
			seed = parts[1]
			continue
		}
		opt := &Options{}
		for _, o := range strings.Fields(parts[0]) {
			if d, ok := strings.CutPrefix(o, "dir="); ok {
				opt.Direction = map[string]Direction{"rtl": RTL, "ttb": TTB}[d]
				continue
			}
			for _, s := range strings.Split(o, ",") {
				ft, err := ParseFeature(s)
				if err != nil {
					t.Fatal(err)
				}
				opt.Features = append(opt.Features, ft)
			}
		}
		var text []rune
		for _, h := range strings.Fields(parts[1]) {
			r, err := strconv.ParseUint(h, 16, 32)
			if err != nil {
				t.Fatal(err)
			}
			text = append(text, rune(r))
		}
		n++
		if got := formatGlyphs(Shape(f, text, opt)); got != parts[2] {
			if bad++; bad <= 10 {
				t.Errorf("font %s, %q %s:\n got %s\nwant %s", seed, parts[0], parts[1], got, parts[2])
			}
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if n < 200 {
		t.Errorf("only %d cases", n)
	}
	t.Logf("%d cases, %d differ", n, bad)
}

// TestAATLookupFormat10: HarfBuzz does not read this format in morx, so
// the golden file has none.
func TestAATLookupFormat10(t *testing.T) {
	for size, vals := range map[byte][]byte{
		1: {7, 9},
		2: {0, 7, 0, 9},
		4: {0, 0, 0, 7, 0, 0, 0, 9},
	} {
		l := append(data{0, 10, 0, size, 0, 5, 0, 2}, vals...)
		for g, want := range map[uint32]uint32{5: 7, 6: 9} {
			if v, ok := aatLookup(l, g, 100); !ok || v != want {
				t.Errorf("size %d: glyph %d = %d, %v, want %d", size, g, v, ok, want)
			}
		}
		for _, g := range []uint32{4, 7} {
			if v, ok := aatLookup(l, g, 100); ok {
				t.Errorf("size %d: glyph %d = %d, want none", size, g, v)
			}
		}
		if v, ok := aatLookup(l[:len(l)-1], 6, 100); ok {
			t.Errorf("size %d, cut short: glyph 6 = %d, want none", size, v)
		}
	}
}

// TestMorxStuck: a machine that never advances is moved on, and the text
// survives it.
func TestMorxStuck(t *testing.T) {
	f := loadFontFile(t, "testdata/morx.ttf")
	// Insertion: four classes, one state, whose one entry inserts glyph 40
	// at each glyph and stays.
	body := data{0, 0, 0, 4, 0, 0, 0, 20, 0, 0, 0, 28, 0, 0, 0, 36, 0, 0, 0, 44,
		0, 8, 0, 1, 0, 0, 0, 0, // no classes
		0, 0, 0, 0, 0, 0, 0, 0, // one state
		0, 0, 0x48, 0x20, 0, 0, 0xFF, 0xFF,
		0, 40}
	f.morx = &morxTable{chains: []morxChain{{defaultFlags: 1,
		subtables: []morxSubtable{{coverage: 0x20000005, flags: 1, body: body}}}}}
	var kept []uint16
	for _, g := range Shape(f, []rune("abc"), nil) {
		if g.ID != 40 {
			kept = append(kept, uint16(g.ID))
		}
	}
	if !slices.Equal(kept, []uint16{1, 2, 3}) {
		t.Errorf("letters left: %v, want 1 2 3", kept)
	}
}

// FuzzMorx puts a random morx table on a font. Inputs run for a while, so
// add -fuzzminimizetime 20x.
func FuzzMorx(f *testing.F) {
	raw, err := os.ReadFile("testdata/morx.golden.txt")
	if err != nil {
		f.Fatal(err)
	}
	n := 0
	for _, l := range strings.Split(string(raw), "\n") {
		if p := strings.Split(l, "\t"); p[0] == "font" && n < 20 {
			b, err := hex.DecodeString(p[2])
			if err != nil {
				f.Fatal(err)
			}
			f.Add(b)
			n++
		}
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) > 1<<14 {
			return
		}
		sf := loadFontFile(t, "testdata/morx.ttf")
		sf.morx = parseMorx(b, sf.SFNT().Table("feat"))
		checkShape(t, sf)
		Shape(sf, []rune("abcdefgh \u05d0\u05d1\u0627\u200d\U0001F1FA\U0001F1F8"), nil)
	})
}
