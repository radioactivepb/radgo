package width

import (
	"bufio"
	"compress/gzip"
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestEastAsianWidth checks Rune against the official EastAsianWidth.txt
// (testdata, same Unicode version as the tables): every Wide and Fullwidth
// code point is 2 cells wide (except the seven combining marks below, which
// Rune makes zero-width like wcwidth), and no other listed code point is
// wider than 1. Ambiguous is true for class A but for what takes no cell.
// wideMarks are Wide in EastAsianWidth.txt and General_Category Mn, so Rune
// gives them no cell of their own.
var wideMarks = map[rune]bool{0x302A: true, 0x302B: true, 0x302C: true, 0x302D: true,
	0x3099: true, 0x309A: true, 0x16FE4: true}

func TestEastAsianWidth(t *testing.T) {
	f, err := os.Open("testdata/EastAsianWidth.txt.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(z)
	n, bad := 0, 0
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "#")
		rng, class, ok := strings.Cut(line, ";")
		if !ok {
			continue
		}
		class = strings.TrimSpace(class)
		loS, hiS, isRange := strings.Cut(strings.TrimSpace(rng), "..")
		lo, err := strconv.ParseUint(loS, 16, 32)
		if err != nil {
			t.Fatal(err)
		}
		hi := lo
		if isRange {
			if hi, err = strconv.ParseUint(hiS, 16, 32); err != nil {
				t.Fatal(err)
			}
		}
		for r := rune(lo); r <= rune(hi); r++ {
			n++
			got := Rune(r)
			if want := class == "A" && got == 1; Ambiguous(r) != want {
				t.Errorf("U+%04X (EAW=%s): Ambiguous = %v", r, class, !want)
			}
			wide := class == "W" || class == "F"
			if wide && got != 2 && !(got == 0 && wideMarks[r]) || !wide && got > 1 {
				bad++
				if bad <= 20 {
					t.Errorf("U+%04X (EAW=%s): Rune = %d", r, class, got)
				}
			}
		}
	}
	if n < 300000 {
		t.Errorf("only %d code points read", n)
	}
	t.Logf("%d code points, %d failures", n, bad)
}
