package sfnt

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// bruteCoverage asks valid about every code point.
func bruteCoverage(valid func(rune) bool) RangeSet {
	var out RangeSet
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

func head(rs RangeSet) RangeSet { return rs[:min(len(rs), 8)] }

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
			got, err := ReadCoverage(bytes.NewReader(b), i, 0)
			if err != nil {
				t.Fatal(name, i, err)
			}
			if want := f.Coverage(); !slices.Equal(got, want) || len(got) == 0 {
				t.Fatalf("%s font %d: ReadCoverage %v, Coverage %v", name, i, head(got), head(want))
			}
		}
	}
	b, _ := os.ReadFile("testdata/dejavu-subset.ttf")
	cov, _ := ReadCoverage(bytes.NewReader(b), 0, 0)
	if !cov.Contains('A') || cov.Contains(0x4E00) {
		t.Errorf("dejavu-subset: Contains('A') = %v, Contains(U+4E00) = %v", cov.Contains('A'), cov.Contains(0x4E00))
	}
	if _, err := ReadCoverage(bytes.NewReader([]byte("not a font at all")), 0, 0); err == nil {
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
		want      RangeSet
	}{
		{"f12 sorted", cmapTable{sub: cmap12(12, [3]uint32{0x20, 0x7e, 1}, [3]uint32{0x4e00, 0x4e05, 100}), format: 12}, 1000,
			RangeSet{{0x20, 0x7e}, {0x4e00, 0x4e05}}},
		{"f12 glyph 0 and past numGlyphs", cmapTable{sub: cmap12(12, [3]uint32{0x40, 0x4f, 0}, [3]uint32{0x60, 0x6f, 5}), format: 12}, 10,
			RangeSet{{0x41, 0x49}, {0x60, 0x64}}},
		{"f12 touching groups merge", cmapTable{sub: cmap12(12, [3]uint32{0x40, 0x4f, 1}, [3]uint32{0x50, 0x5f, 30}), format: 12}, 100,
			RangeSet{{0x40, 0x5f}}},
		{"f12 past U+10FFFF", cmapTable{sub: cmap12(12, [3]uint32{0x10fff0, 0x110010, 1}, [3]uint32{0x200000, 0x200001, 1}), format: 12}, 100,
			RangeSet{{0x10fff0, 0x10ffff}}},
		// A start glyph near 2^32: lookup must not wrap to small glyph
		// IDs (radlib-go #141 review), so nothing is covered.
		{"f12 start glyph near 2^32", cmapTable{sub: cmap12(12, [3]uint32{0x41, 0x45, 0xffffffff}), format: 12}, 10,
			nil},
		{"f13", cmapTable{sub: cmap12(13, [3]uint32{0x40, 0x4f, 3}, [3]uint32{0x60, 0x6f, 0}, [3]uint32{0x70, 0x7f, 50}), format: 13}, 10,
			RangeSet{{0x40, 0x4f}}},
		{"f4", cmapTable{sub: cmap4Table([3]uint16{0x20, 0x7e, 0xffe3}, [3]uint16{0x100, 0x10f, 0}), format: 4}, 0x200,
			RangeSet{{0x20, 0x7e}, {0x100, 0x10f}}},
		{"f4 symbol", cmapTable{sub: cmap4Table([3]uint16{0xf020, 0xf07e, 0x0fe3}), format: 4, symbol: true}, 0x100,
			RangeSet{{0x20, 0x7e}, {0xf020, 0xf07e}}},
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

func TestRangeSetContains(t *testing.T) {
	rs := RangeSet{{0x20, 0x7e}, {0x100, 0x100}, {0x4e00, 0x9fff}}
	for r, want := range map[rune]bool{0x1f: false, 0x20: true, 0x7e: true, 0x7f: false, 0x100: true, 0x101: false, 0x5000: true, 0xa000: false, -1: false} {
		if got := rs.Contains(r); got != want {
			t.Errorf("Contains(%U) = %v", r, got)
		}
	}
	if RangeSet(nil).Contains('a') {
		t.Error("nil Contains")
	}
}

// TestReadCoverageLimits checks maxGroups: zero is the default, a
// subtable or a result past the limit is ErrTooLarge, negative is no
// limit.
func TestReadCoverageLimits(t *testing.T) {
	base := fontTables(t, "dejavu-subset.ttf")
	withCmap := func(sub []byte) []byte {
		tables := map[string][]byte{}
		for k, v := range base {
			tables[k] = v
		}
		// cmap header with one (3, 10) record pointing at sub.
		c := []byte{0, 0, 0, 1, 0, 3, 0, 10, 0, 0, 0, 12}
		tables["cmap"] = append(c, sub...)
		return assemble(tables, false)
	}
	// Alternating groups: 1000 groups, 1000 ranges.
	var groups [][3]uint32
	for k := range uint32(1000) {
		groups = append(groups, [3]uint32{0x1000 + 2*k, 0x1000 + 2*k, 1})
	}
	font := withCmap(cmap12(12, groups...))
	for _, tc := range []struct {
		max     int
		wantErr bool
	}{{0, false}, {-1, false}, {1000, false}, {999, true}, {1, true}} {
		cov, err := ReadCoverage(bytes.NewReader(font), 0, tc.max)
		if tc.wantErr {
			if !errors.Is(err, ErrTooLarge) {
				t.Errorf("maxGroups %d: err %v, want ErrTooLarge", tc.max, err)
			}
			continue
		}
		if err != nil || len(cov) != 1000 {
			t.Errorf("maxGroups %d: %d ranges, err %v", tc.max, len(cov), err)
		}
	}
	// Few groups that the slow path (unsorted) splits into many ranges
	// are refused by the result check.
	font = withCmap(cmap12(12, [3]uint32{0x100, 0x1ff, 1}, [3]uint32{0x20, 0x2f, 1}))
	if _, err := ReadCoverage(bytes.NewReader(font), 0, 2); err != nil {
		t.Errorf("2 merged ranges: %v", err)
	}
	if _, err := ReadCoverage(bytes.NewReader(font), 0, 1); !errors.Is(err, ErrTooLarge) {
		t.Errorf("2 ranges, limit 1: err %v, want ErrTooLarge", err)
	}
}

// TestReadCoverageDuplicateCmap checks that a directory repeating cmap
// with a huge length is refused at once rather than read per entry
// (radlib-go #141 review blocker).
func TestReadCoverageDuplicateCmap(t *testing.T) {
	font := assemble(fontTables(t, "dejavu-subset.ttf"), false)
	nt := int(binary.BigEndian.Uint16(font[4:]))
	const extra = 4000
	dir := slices.Clone(font[12 : 12+16*nt])
	var rec []byte
	for k := 0; k < nt; k++ {
		if string(dir[16*k:16*k+4]) == "cmap" {
			rec = slices.Clone(dir[16*k : 16*k+16])
		}
	}
	binary.BigEndian.PutUint32(rec[12:], 0xfffffff0) // claimed length
	for range extra {
		dir = append(dir, rec...)
	}
	hdr := slices.Clone(font[:12])
	binary.BigEndian.PutUint16(hdr[4:], uint16(nt+extra))
	// The table offsets are not moved: the directory is refused before
	// they matter.
	bad := append(append(hdr, dir...), font[12+16*nt:]...)
	if _, err := ReadCoverage(bytes.NewReader(bad), 0, 0); !errors.Is(err, ErrMalformed) {
		t.Fatalf("duplicate cmap: err %v, want ErrMalformed", err)
	}
	// Through a reader that hides its size, too.
	if _, err := ReadCoverage(onlyReaderAt{bytes.NewReader(bad)}, 0, 0); !errors.Is(err, ErrMalformed) {
		t.Fatalf("duplicate cmap, size unknown: err %v, want ErrMalformed", err)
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
	f.Add(cmap12(12, [3]uint32{0x41, 0x45, 0xffffffff}))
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
		got, err := ReadCoverage(bytes.NewReader(font), 0, -1)
		if err != nil {
			t.Fatal(err)
		}
		if want := fnt.Coverage(); !slices.Equal(got, want) {
			t.Fatalf("ReadCoverage %v, Coverage %v", head(got), head(want))
		}
	})
}
