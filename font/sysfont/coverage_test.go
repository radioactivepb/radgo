package sysfont

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// coverageFonts scans a directory holding copies of sfnt test fonts:
// DejaVu Sans and Cantarell have U+FB01 (ﬁ), Inter does not, only
// "Composite Test" has 'K', and none has 'b'.
func coverageFonts(t *testing.T) (string, []Font) {
	t.Helper()
	dir := t.TempDir()
	for _, n := range []string{"dejavu-subset.ttf", "inter-subset.otf", "cantarell-subset.otf", "composite.ttf", "pair.ttc"} {
		b, err := os.ReadFile(filepath.Join("../sfnt/testdata", n))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, n), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fonts := Scan(dir)
	if len(fonts) != 6 {
		t.Fatalf("%d fonts, want 6", len(fonts))
	}
	return dir, fonts
}

func families(fs []Font) []string {
	var out []string
	for _, f := range fs {
		out = append(out, f.Family+"/"+filepath.Base(f.Path))
	}
	return out
}

func TestCoverageFonts(t *testing.T) {
	_, fonts := coverageFonts(t)
	c := NewCoverage(fonts)
	for _, tc := range []struct {
		r    rune
		want []string
	}{
		{'ﬁ', []string{"Cantarell/cantarell-subset.otf", "DejaVu Sans/dejavu-subset.ttf", "DejaVu Sans/pair.ttc"}},
		{'K', []string{"Composite Test/composite.ttf"}},
		{'b', nil},
		{-1, nil},
		{0x10ffff + 1, nil},
	} {
		for range 2 { // the second time from the cache
			got := families(c.Fonts(tc.r))
			if len(got) != len(tc.want) {
				t.Fatalf("Fonts(%U) = %q, want %q", tc.r, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("Fonts(%U) = %q, want %q", tc.r, got, tc.want)
				}
			}
		}
	}
	if n := len(c.Fonts('A')); n != 6 {
		t.Errorf("Fonts('A'): %d fonts, want 6", n)
	}
}

func TestCoverageMatch(t *testing.T) {
	dir, fonts := coverageFonts(t)
	c := NewCoverage(fonts)
	// A named family that has the character wins.
	if f, ok := c.Match('ﬁ', []string{"Inter", "dejavu sans"}, 400, false); !ok || f.Family != "DejaVu Sans" {
		t.Errorf("Match(ﬁ, Inter, DejaVu) = %s %v", f.Family, ok)
	}
	// Only the named families' cmaps are read when one has it.
	for i, f := range fonts {
		if c.read[i] != (f.Family == "Inter" || f.Family == "DejaVu Sans") {
			t.Errorf("font %d (%s) read = %v", i, f.Family, c.read[i])
		}
	}
	// Otherwise any font that has it.
	if f, ok := c.Match('K', []string{"Inter"}, 700, true); !ok || f.Family != "Composite Test" {
		t.Errorf("Match(K, Inter) = %s %v", f.Family, ok)
	}
	if f, ok := c.Match('ﬁ', nil, 400, false); !ok || f.Family != "Cantarell" {
		t.Errorf("Match(ﬁ) = %s %v, want the first that has it", f.Family, ok)
	}
	if _, ok := c.Match('b', []string{"Inter"}, 400, false); ok {
		t.Error("Match('b') found a font")
	}
	// A font that disappears after Scan contains nothing.
	os.Remove(filepath.Join(dir, "composite.ttf"))
	if got := NewCoverage(fonts).Fonts('K'); len(got) != 0 {
		t.Errorf("removed font still matched: %q", families(got))
	}
}

func TestCoverageCacheBound(t *testing.T) {
	_, fonts := coverageFonts(t)
	c := NewCoverage(fonts)
	for r := rune(0); r < maxCachedRunes+100; r++ {
		c.Fonts(r)
	}
	if len(c.byRune) > maxCachedRunes {
		t.Fatalf("cache holds %d runes", len(c.byRune))
	}
	if len(c.Fonts('A')) != 6 {
		t.Fatal("wrong answer after the cache was dropped")
	}
}

func TestCoverageConcurrent(t *testing.T) {
	_, fonts := coverageFonts(t)
	c := NewCoverage(fonts)
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for r := rune(0x20); r < 0x200; r++ {
				if g%2 == 0 {
					c.Fonts(r)
				} else {
					c.Match(r, []string{"Inter"}, 400, false)
				}
			}
		}()
	}
	wg.Wait()
}

func BenchmarkCoverageMatch(b *testing.B) {
	fonts := Scan()
	if len(fonts) == 0 {
		b.Skip("no system fonts")
	}
	c := NewCoverage(fonts)
	c.Match(0x2603, Monospace(), 400, false) // read every cmap once
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c.Match(0x2603, Monospace(), 400, false)
	}
}
