package sysfont

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
)

// coverageFonts scans a directory holding copies of sfnt test fonts:
// DejaVu Sans and Cantarell have U+FB01 (ﬁ), Inter does not, only
// "Composite Test" has 'K', and none has 'b'.
func coverageFonts(t testing.TB) (string, []Font) {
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

func TestIndexFonts(t *testing.T) {
	_, fonts := coverageFonts(t)
	c := NewIndex(fonts, nil)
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

func TestIndexMatch(t *testing.T) {
	dir, fonts := coverageFonts(t)
	c := NewIndex(fonts, nil)
	// A named family that has the character wins; names compare as
	// strings.EqualFold does (U+017F long s folds to s).
	if f, ok := c.Match('ﬁ', []string{"Inter", "dejavu \u017Fans"}, 400, false); !ok || f.Family != "DejaVu Sans" {
		t.Errorf("Match(ﬁ, Inter, DejaVu) = %s %v", f.Family, ok)
	}
	// Only the named families' cmaps are read when one has it.
	for i, f := range fonts {
		if read := c.sets[i].read.Load(); read != (f.Family == "Inter" || f.Family == "DejaVu Sans") {
			t.Errorf("font %d (%s) read = %v", i, f.Family, read)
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
	if got := NewIndex(fonts, nil).Fonts('K'); len(got) != 0 {
		t.Errorf("removed font still matched: %q", families(got))
	}
}

func TestIndexMatchText(t *testing.T) {
	_, fonts := coverageFonts(t)
	x := NewIndex(fonts, nil)
	for _, c := range []struct {
		text     string
		families []string
		want     string // "" for no font
	}{
		{"ﬁ", []string{"Inter"}, "Cantarell"},
		{"AV", []string{"Inter"}, "Inter"},
		{"Aﬁ", []string{"Inter", "DejaVu Sans"}, "DejaVu Sans"}, // Inter has only the A
		{"Kﬁ", []string{"DejaVu Sans"}, ""},                     // each in a font, no font with both
		{"b", nil, ""},
		{"", []string{"Inter"}, "Inter"},
		{"", nil, fonts[0].Family},
	} {
		f, ok := x.MatchText(c.text, c.families, 400, false)
		if f.Family != c.want || ok != (c.want != "") {
			t.Errorf("MatchText(%q, %q) = %q %v, want %q", c.text, c.families, f.Family, ok, c.want)
		}
	}
	for _, r := range []rune{-1, 0xD800, 0x110000} { // not U+FFFD, which DejaVu Sans has
		if f, ok := x.Match(r, nil, 400, false); ok {
			t.Errorf("Match(%#x) = %q", r, f.Family)
		}
	}
	if _, ok := NewIndex(nil, nil).MatchText("", nil, 400, false); ok {
		t.Error("a font from no fonts")
	}
}

// TestIndexMatchTextNoGlyph: characters that need no glyph are not
// looked for, while Match still looks for the one it is given.
func TestIndexMatchTextNoGlyph(t *testing.T) {
	_, fonts := coverageFonts(t)
	x := NewIndex(fonts, nil)
	const none = "\x00\t\n\r\x7f\u0085\u009f\u2028\u2029\u00ad\u034f\u200b\u200c\u200d\u200e\u200f" +
		"\u202a\u2066\u2069\ufe0f\ufeff\U000e0061\U000e0100\xff\xed\xa0\x80"
	if got := drawn(none); got != "" {
		t.Errorf("drawn left %q of characters that need no glyph", got)
	}
	// A space and a Hangul filler are drawn.
	for _, s := range []string{"", "a b", "\u00a0\u3000\u115f\u3164", "\ufffd", "é한😀"} {
		if got := drawn(s); got != s {
			t.Errorf("drawn(%q) = %q", s, got)
		}
	}
	if got := drawn("\nA\u200dV\xffﬁ\t"); got != "AVﬁ" {
		t.Errorf("drawn = %q, want AVﬁ", got)
	}
	for _, c := range []struct {
		text     string
		families []string
		want     string
	}{
		{"A\n", []string{"Inter"}, "Inter"},
		{"\tA\u200dV\ufe0f\xff", []string{"Inter"}, "Inter"},
		{"\r\nﬁ", nil, "Cantarell"},
		{none, []string{"Inter"}, "Inter"},
		{none, nil, fonts[0].Family},
		{"Kﬁ\n", []string{"DejaVu Sans"}, ""},
	} {
		f, ok := x.MatchText(c.text, c.families, 400, false)
		if f.Family != c.want || ok != (c.want != "") {
			t.Errorf("MatchText(%q, %q) = %q %v, want %q", c.text, c.families, f.Family, ok, c.want)
		}
	}
	// No test font has U+FFFD or these, so a U+FFFD written in the text
	// finds nothing, and Match of one of them finds nothing either.
	if f, ok := x.MatchText("A\ufffd", []string{"Inter"}, 400, false); ok {
		t.Errorf("MatchText(A U+FFFD) = %q", f.Family)
	}
	only := []rune{'\n', 0x200D, 0xFE0F, 0xFFFD}
	for _, r := range only {
		if f, ok := x.Match(r, []string{"Inter"}, 400, false); ok {
			t.Errorf("Match(%U) = %q", r, f.Family)
		}
	}
	// Match returns the font that has the character itself.
	x = NewIndex(fonts, nil)
	last := len(fonts) - 1
	for i := range fonts {
		x.sets[i].once.Do(func() {})
	}
	x.sets[last].set = sfnt.RangeSet{{Lo: '\n', Hi: '\n'}, {Lo: 0x200D, Hi: 0x200D}, {Lo: 0xFE0F, Hi: 0xFE0F}, {Lo: 0xFFFD, Hi: 0xFFFD}}
	for _, r := range only {
		if f, ok := x.Match(r, []string{"Inter"}, 400, false); !ok || f != fonts[last] {
			t.Errorf("Match(%U) = %q %v, want the font that has it", r, f.Family, ok)
		}
	}
}

func TestIndexCacheBound(t *testing.T) {
	_, fonts := coverageFonts(t)
	c := NewIndex(fonts, nil)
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

func TestIndexConcurrent(t *testing.T) {
	_, fonts := coverageFonts(t)
	c := NewIndex(fonts, nil)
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

func BenchmarkIndexMatch(b *testing.B) {
	_, fonts := coverageFonts(b)
	c := NewIndex(fonts, nil)
	c.Match(0x2603, Monospace(), 400, false) // read every cmap once
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c.Match(0x2603, Monospace(), 400, false)
	}
}

func TestFoldKey(t *testing.T) {
	for _, p := range [][2]string{{"DejaVu Sans", "dejavu sans"}, {"\u017Fans", "SANS"}, {"K", "\u212A"}, {"\xff", "\xfe"}, {"Straße", "STRASSE"}, {"ı", "I"}} {
		if got, want := foldKey(p[0]) == foldKey(p[1]), strings.EqualFold(p[0], p[1]); got != want {
			t.Errorf("foldKey(%q) == foldKey(%q): %v, EqualFold %v", p[0], p[1], got, want)
		}
	}
}

// TestIndexMaxCmapGroups checks that a font past the limit contains
// nothing while the others still answer.
func TestIndexMaxCmapGroups(t *testing.T) {
	_, fonts := coverageFonts(t)
	if n := len(NewIndex(fonts, &IndexOptions{MaxCmapGroups: 1}).Fonts('A')); n != 0 {
		t.Errorf("limit 1: Fonts('A') gives %d fonts, want 0 (each test font has several ranges)", n)
	}
	if n := len(NewIndex(fonts, &IndexOptions{MaxCmapGroups: -1}).Fonts('A')); n != 6 {
		t.Errorf("no limit: Fonts('A') gives %d fonts, want 6", n)
	}
}

// TestIndexShares: an Index takes what the last Scan's has read, unless the
// file has changed since.
func TestIndexShares(t *testing.T) {
	_, fonts := coverageFonts(t)
	old := installed.Load()
	defer installed.Store(old)
	in := NewIndex(fonts, nil)
	installed.Store(in)
	in.Fonts('A') // reads all
	fake := sfnt.RangeSet{{Lo: 0xE000, Hi: 0xE000}}
	for i := range in.sets {
		in.sets[i].set = fake
	}
	changed := fonts[1].Path
	if err := os.Chtimes(changed, time.Unix(1, 0), time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	x := NewIndex(fonts, nil)
	for i, f := range fonts {
		shared := slices.Equal(x.set(i), fake)
		if shared != (f.Path != changed) {
			t.Errorf("%s: shared %v", f.Path, shared)
		}
	}
}
