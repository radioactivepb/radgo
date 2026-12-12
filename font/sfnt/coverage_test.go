package sfnt

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// bruteCoverage asks valid about every code point.
func bruteCoverage(valid func(rune) bool) []RuneRange {
	var out []RuneRange
	for r := rune(0); r <= maxRune; r++ {
		if !valid(r) {
			continue
		}
		if n := len(out); n > 0 && out[n-1].Hi+1 == r {
			out[n-1].Hi = r
		} else {
			out = append(out, RuneRange{r, r})
		}
	}
	return out
}

func checkCoverageOf(t *testing.T, f *Font) {
	t.Helper()
	got := f.Coverage()
	want := bruteCoverage(func(r rune) bool { return f.GlyphIndex(r) != 0 })
	if !slices.Equal(got, want) {
		t.Fatalf("Coverage = %d ranges %v, GlyphIndex gives %d ranges %v", len(got), head(got), len(want), head(want))
	}
}

func head(rs []RuneRange) []RuneRange { return rs[:min(len(rs), 8)] }

func TestCoverageTestdata(t *testing.T) {
	names, _ := filepath.Glob("testdata/*.[ot]t[fc]")
	if len(names) < 5 {
		t.Fatalf("found %d test fonts", len(names))
	}
	for _, name := range names {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		_, n, err := ReadInfo(bytes.NewReader(b), 0)
		if err != nil {
			t.Fatal(name, err)
		}
		for i := 0; i < n; i++ {
			var f *Font
			if n > 1 {
				c, err := ParseCollection(b)
				if err != nil {
					t.Fatal(err)
				}
				if f, err = c.Font(i); err != nil {
					t.Fatal(name, i, err)
				}
			} else if f, err = Parse(b); err != nil {
				t.Fatal(name, err)
			}
			checkCoverageOf(t, f)
			got, err := ReadCoverage(bytes.NewReader(b), i)
			if err != nil {
				t.Fatal(name, i, err)
			}
			if want := f.Coverage(); !slices.Equal(got, want) || len(got) == 0 {
				t.Fatalf("%s font %d: ReadCoverage %v, Coverage %v", name, i, head(got), head(want))
			}
		}
	}
	b, _ := os.ReadFile("testdata/dejavu-subset.ttf")
	cov, _ := ReadCoverage(bytes.NewReader(b), 0)
	if !Covers(cov, 'A') || Covers(cov, 0x4E00) {
		t.Errorf("dejavu-subset: Covers('A') = %v, Covers(U+4E00) = %v", Covers(cov, 'A'), Covers(cov, 0x4E00))
	}
	if _, err := ReadCoverage(bytes.NewReader([]byte("not a font at all")), 0); err == nil {
		t.Error("ReadCoverage of junk: no error")
	}
}

// cmap12 builds a format 12 (or 13) subtable from groups of start, end,
// glyph.
func cmap12(format uint16, groups ...[3]uint32) []byte {
	b := binary.BigEndian.AppendUint16(nil, format)
	b = binary.BigEndian.AppendUint16(b, 0)
	b = binary.BigEndian.AppendUint32(b, uint32(16+12*len(groups)))
	b = binary.BigEndian.AppendUint32(b, 0)
	b = binary.BigEndian.AppendUint32(b, uint32(len(groups)))
	for _, g := range groups {
		for _, v := range g {
			b = binary.BigEndian.AppendUint32(b, v)
		}
	}
	return b
}

// cmap4 builds a format 4 subtable from segments of start, end, delta,
// with idRangeOffset 0 (the 0xFFFF end segment is added).
func cmap4Table(segs ...[3]uint16) []byte {
	segs = append(segs, [3]uint16{0xffff, 0xffff, 1})
	n := len(segs)
	b := binary.BigEndian.AppendUint16(nil, 4)
	b = binary.BigEndian.AppendUint16(b, uint16(16+8*n))
	b = binary.BigEndian.AppendUint16(b, 0)
	b = binary.BigEndian.AppendUint16(b, uint16(2*n))
	b = append(b, 0, 0, 0, 0, 0, 0)
	for _, s := range segs {
		b = binary.BigEndian.AppendUint16(b, s[1])
	}
	b = append(b, 0, 0)
	for _, s := range segs {
		b = binary.BigEndian.AppendUint16(b, s[0])
	}
	for _, s := range segs {
		b = binary.BigEndian.AppendUint16(b, s[2])
	}
	for range segs {
		b = append(b, 0, 0)
	}
	return b
}

func TestCoverageSubtables(t *testing.T) {
	for _, tc := range []struct {
		name      string
		c         cmapTable
		numGlyphs int
		want      []RuneRange
	}{
		{"f12 sorted", cmapTable{sub: cmap12(12, [3]uint32{0x20, 0x7e, 1}, [3]uint32{0x4e00, 0x4e05, 100}), format: 12}, 1000,
			[]RuneRange{{0x20, 0x7e}, {0x4e00, 0x4e05}}},
		{"f12 glyph 0 and past numGlyphs", cmapTable{sub: cmap12(12, [3]uint32{0x40, 0x4f, 0}, [3]uint32{0x60, 0x6f, 5}), format: 12}, 10,
			[]RuneRange{{0x41, 0x49}, {0x60, 0x64}}},
		{"f12 touching groups merge", cmapTable{sub: cmap12(12, [3]uint32{0x40, 0x4f, 1}, [3]uint32{0x50, 0x5f, 30}), format: 12}, 100,
			[]RuneRange{{0x40, 0x5f}}},
		{"f12 past U+10FFFF", cmapTable{sub: cmap12(12, [3]uint32{0x10fff0, 0x110010, 1}, [3]uint32{0x200000, 0x200001, 1}), format: 12}, 100,
			[]RuneRange{{0x10fff0, 0x10ffff}}},
		{"f13", cmapTable{sub: cmap12(13, [3]uint32{0x40, 0x4f, 3}, [3]uint32{0x60, 0x6f, 0}, [3]uint32{0x70, 0x7f, 50}), format: 13}, 10,
			[]RuneRange{{0x40, 0x4f}}},
		{"f4", cmapTable{sub: cmap4Table([3]uint16{0x20, 0x7e, 0xffe3}, [3]uint16{0x100, 0x10f, 0}), format: 4}, 0x200,
			[]RuneRange{{0x20, 0x7e}, {0x100, 0x10f}}},
		{"f4 symbol", cmapTable{sub: cmap4Table([3]uint16{0xf020, 0xf07e, 0x0fe3}), format: 4, symbol: true}, 0x100,
			[]RuneRange{{0x20, 0x7e}, {0xf020, 0xf07e}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.c.coverage(tc.numGlyphs)
			if !slices.Equal(got, tc.want) {
				t.Errorf("coverage = %v, want %v", got, tc.want)
			}
			brute := bruteCoverage(func(r rune) bool { g := tc.c.lookup(r); return g != 0 && int(g) < tc.numGlyphs })
			if !slices.Equal(got, brute) {
				t.Errorf("coverage = %v, lookup gives %v", got, brute)
			}
		})
	}
	// Unsorted and overlapping groups take the slow path and still agree
	// with lookup's binary search.
	for _, groups := range [][][3]uint32{
		{{0x60, 0x6f, 1}, {0x40, 0x4f, 1}},
		{{0x40, 0x6f, 1}, {0x50, 0x5f, 60}},
		{{0x40, 0x3f, 1}, {0x50, 0x5f, 1}},
	} {
		c := cmapTable{sub: cmap12(12, groups...), format: 12}
		brute := bruteCoverage(func(r rune) bool { g := c.lookup(r); return g != 0 && int(g) < 100 })
		if got := c.coverage(100); !slices.Equal(got, brute) {
			t.Errorf("groups %v: coverage = %v, lookup gives %v", groups, got, brute)
		}
	}
}

func TestCovers(t *testing.T) {
	rs := []RuneRange{{0x20, 0x7e}, {0x100, 0x100}, {0x4e00, 0x9fff}}
	for r, want := range map[rune]bool{0x1f: false, 0x20: true, 0x7e: true, 0x7f: false, 0x100: true, 0x101: false, 0x5000: true, 0xa000: false, -1: false} {
		if got := Covers(rs, r); got != want {
			t.Errorf("Covers(%U) = %v", r, got)
		}
	}
	if Covers(nil, 'a') {
		t.Error("Covers(nil)")
	}
}

// FuzzCoverage checks that Coverage agrees with GlyphIndex for any cmap.
//
//	go test -run '^$' -fuzz '^FuzzCoverage$' -fuzztime 1m
func FuzzCoverage(f *testing.F) {
	base := fontTables(f, "dejavu-subset.ttf")
	for _, s := range []string{"dejavu-subset.ttf", "inter-subset.otf"} {
		f.Add(fontTables(f, s)["cmap"])
	}
	f.Add(cmap12(12, [3]uint32{0x60, 0x6f, 1}, [3]uint32{0x40, 0x4f, 1}))
	f.Fuzz(func(t *testing.T, b []byte) {
		tables := map[string][]byte{}
		for k, v := range base {
			tables[k] = v
		}
		tables["cmap"] = b
		font := assemble(tables, false)
		fnt, err := Parse(font)
		if err != nil {
			return
		}
		checkCoverageOf(t, fnt)
		got, err := ReadCoverage(bytes.NewReader(font), 0)
		if err != nil {
			t.Fatal(err)
		}
		if want := fnt.Coverage(); !slices.Equal(got, want) {
			t.Fatalf("ReadCoverage %v, Coverage %v", head(got), head(want))
		}
	})
}
