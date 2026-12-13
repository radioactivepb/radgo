package norm

import (
	"testing"
	"unicode/utf8"
)

// compTriples returns the (first, second, composite) triples of the
// generated table.
func compTriples() [][3]rune {
	g := func(i int) rune {
		return rune(compData[i])<<24 | rune(compData[i+1])<<16 | rune(compData[i+2])<<8 | rune(compData[i+3])
	}
	var out [][3]rune
	for i := 0; i < len(compData); i += 12 {
		out = append(out, [3]rune{g(i), g(i + 4), g(i + 8)})
	}
	return out
}

// TestComposeTable checks every pair of the table against the forms: the
// composite is in NFC, a and b are canonically equivalent to it, and NFC
// of a and b is the composite whenever a is a starter in NFC.
func TestComposeTable(t *testing.T) {
	triples := compTriples()
	if len(triples) < 900 {
		t.Fatalf("only %d primary composites", len(triples))
	}
	for _, p := range triples {
		a, b, c := p[0], p[1], p[2]
		if got, ok := Compose(a, b); !ok || got != c {
			t.Errorf("Compose(%U, %U) = %U, %v; want %U", a, b, got, ok, c)
		}
		pair, comp := string(a)+string(b), string(c)
		if NFD.String(pair) != NFD.String(comp) {
			t.Errorf("%U %U is not canonically equivalent to %U", a, b, c)
		}
		if !NFC.IsNormalString(comp) {
			t.Errorf("%U is not in NFC", c)
		}
		if CombiningClass(a) == 0 && NFC.IsNormalString(string(a)) && NFC.String(pair) != comp {
			t.Errorf("NFC(%U %U) = %+q, want %U", a, b, NFC.String(pair), c)
		}
	}
}

// TestComposeComplete checks that every code point that NFC keeps and
// that decomposes canonically is the Compose of some pair: the NFC of its
// decomposition without one code point, and that code point.
func TestComposeComplete(t *testing.T) {
	n := 0
	for c := rune(0); c <= utf8.MaxRune; c++ {
		if !utf8.ValidRune(c) || (c >= sBase && c < sBase+sCount) {
			continue
		}
		d := Decomposition(c, false)
		if d == nil || !NFC.IsNormalString(string(c)) {
			continue
		}
		n++
		found := false
		for k := range d {
			rest := string(append(append([]rune{}, d[:k]...), d[k+1:]...))
			a := []rune(NFC.String(rest))
			if len(a) == 1 {
				if got, ok := Compose(a[0], d[k]); ok && got == c {
					found = true
					break
				}
			}
		}
		if !found {
			t.Errorf("%U (decomposition %U): no pair composes to it", c, d)
		}
	}
	if n < 900 {
		t.Errorf("only %d composites checked", n)
	}
}

func TestComposeHangul(t *testing.T) {
	for l := rune(0); l < lCount; l++ {
		for v := rune(0); v < vCount; v++ {
			lv, ok := Compose(lBase+l, vBase+v)
			if want := sBase + (l*vCount+v)*tCount; !ok || lv != want {
				t.Fatalf("Compose(%U, %U) = %U, %v; want %U", lBase+l, vBase+v, lv, ok, want)
			}
			if NFC.String(string([]rune{lBase + l, vBase + v})) != string(lv) {
				t.Fatalf("NFC disagrees for %U", lv)
			}
			if _, ok := Compose(lv, tBase); ok {
				t.Fatalf("Compose(%U, U+11A7) composed", lv)
			}
			for tr := rune(1); tr < tCount; tr++ {
				lvt, ok := Compose(lv, tBase+tr)
				if !ok || lvt != lv+tr || NFC.String(string([]rune{lv, tBase + tr})) != string(lvt) {
					t.Fatalf("Compose(%U, %U) = %U, %v", lv, tBase+tr, lvt, ok)
				}
				if _, ok := Compose(lvt, tBase+1); ok {
					t.Fatalf("Compose(%U, %U) composed an LVT syllable", lvt, tBase+1)
				}
			}
		}
	}
}

func TestComposeNot(t *testing.T) {
	for _, p := range [][2]rune{
		{'a', 'b'},
		{0x0915, 0x093C},     // U+0958 is a composition exclusion
		{0x00EA, 0x0323},     // ê + dot below: NFC reorders instead
		{0x0308, 0x0301},     // U+0344 is a non-starter decomposition
		{0x1100, 0x1100},     // L L
		{0x1100, 0x11A8},     // L T
		{0x1161, 0x11A8},     // V T
		{0x1100 + 19, vBase}, // past the modern leading consonants
		{-1, 0x0301}, {'e', -1}, {0x110000, 0x0301}, {'e', 0x110301},
	} {
		if c, ok := Compose(p[0], p[1]); ok {
			t.Errorf("Compose(%U, %U) = %U, want none", p[0], p[1], c)
		}
	}
}
