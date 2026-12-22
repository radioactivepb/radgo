package segment_test

import (
	"bufio"
	"compress/gzip"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/internal/sarun"
	"git.radon.win/radon/radgo/radlib/unicode/linebreak"
	"git.radon.win/radon/radgo/radlib/unicode/linebreak/dict"
	"git.radon.win/radon/radgo/radlib/unicode/segment"
)

// One value serves both packages.
var _ segment.Dictionary = linebreak.Dictionary(nil)

func words(s string, d segment.Dictionary) []string {
	return slices.Collect(segment.WordsOptions(s, &segment.Options{Dictionary: d}))
}

func TestWordsOptions(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"ภาษาไทย", "ภาษา|ไทย"},
		{"ภาษา ไทย", "ภาษา| |ไทย"},
		{"The ภาษาไทย (ภาษา) test.", "The| |ภาษา|ไทย| |(|ภาษา|)| |test|."},
		{"ພາສາລາວ", "ພາສາ|ລາວ"},
		{"ភាសាខ្មែរគឺជាភាសា", "ភាសាខ្មែរ|គឺជា|ភាសា"},
		// Other text next to a run is not part of it.
		{"ภาษาไทย123ภาษา", "ภาษา|ไทย|123|ภาษา"},
		{"abcภาษา_ไทย", "abc|ภาษา|_|ไทย"},
		// Marks with nothing to attach to, or on other text.
		{"\u0e34ภาษาไทย", "\u0e34|ภาษา|ไทย"},
		{"a\u0e34ภาษาไทย", "a\u0e34|ภาษา|ไทย"},
		// Format characters stay with the character before them and do
		// not hide a word from the dictionary.
		{"ภา\u2060ษา\u2060ไทย\u00ad", "ภา\u2060ษา\u2060|ไทย\u00ad"},
		// WB3c: an emoji after a ZWJ belongs to the word.
		{"ภาษาไทย\u200d😀ภาษาไทย", "ภาษา|ไทย\u200d😀|ภาษา|ไทย"},
		// SA scripts without a word list: the run is one word.
		{"ᦀᦁᦂᦃ ᦄᦅ", "ᦀᦁᦂᦃ| |ᦄᦅ"},
		// ICU's list breaks the stacked consonants of this Burmese word.
		{"မစ္စစ်", "မ|စ္စစ်"},
		{"\xffภาษาไทย\xff", "\xff|ภาษา|ไทย|\xff"},
		{"", ""},
	} {
		if got := strings.Join(words(c.in, dict.Default()), "|"); got != c.want {
			t.Errorf("%+q:\n got %q\nwant %q", c.in, got, c.want)
		}
	}
}

// Without a dictionary, and with one on text that has no SA characters,
// the segments are those of Words.
func TestWordsOptionsDefault(t *testing.T) {
	s := "Don't stop, 3.14! ภาษาไทย 中文 \u200d😀 שלום"
	want := slices.Collect(segment.Words(s))
	if got := slices.Collect(segment.WordsOptions(s, nil)); !slices.Equal(got, want) {
		t.Errorf("nil options: %q, want %q", got, want)
	}
	if got := words(s, nil); !slices.Equal(got, want) {
		t.Errorf("nil Dictionary: %q, want %q", got, want)
	}
	s = strings.ReplaceAll(s, "ภาษาไทย", "")
	never := dictFunc(func([]int, []rune) []int { panic("called") })
	if got := words(s, never); !slices.Equal(got, slices.Collect(segment.Words(s))) {
		t.Errorf("no SA text: %q", got)
	}
}

type dictFunc func(dst []int, run []rune) []int

func (f dictFunc) WordBreaks(dst []int, run []rune) []int { return f(dst, run) }

func every(n int) dictFunc {
	return func(dst []int, run []rune) []int {
		for i := n; i < len(run); i += n {
			dst = append(dst, i)
		}
		return dst
	}
}

func hostile(seed uint64) dictFunc {
	return func(dst []int, run []rune) []int {
		r := rand.New(rand.NewPCG(seed, uint64(len(run))))
		for range 3 * len(run) {
			dst = append(dst, r.IntN(len(run)+20)-10)
		}
		return append(dst, -1, 0, len(run), len(run)+1, 1<<30, -1<<31)
	}
}

func bounds(segs []string) []int {
	var out []int
	p := 0
	for _, s := range segs {
		p += len(s)
		out = append(out, p)
	}
	return out
}

// check tests what holds for any dictionary: the segments are s, and
// their boundaries are boundaries of Words, all of them but those between
// two SA characters.
func check(t *testing.T, s string, d segment.Dictionary) {
	t.Helper()
	got := words(s, d)
	if strings.Join(got, "") != s || slices.Contains(got, "") {
		t.Fatalf("%+q: segments %+q", s, got)
	}
	g, all := bounds(got), bounds(slices.Collect(segment.Words(s)))
	for _, p := range g {
		if _, ok := slices.BinarySearch(all, p); !ok {
			t.Fatalf("%+q: boundary at %d, not one of %v", s, p, all)
		}
	}
	// With no breaks from the dictionary, every boundary next to other
	// text must be there still.
	none := bounds(words(s, every(1<<20)))
	for _, p := range none {
		if _, ok := slices.BinarySearch(g, p); !ok {
			t.Fatalf("%+q: no boundary at %d in %v", s, p, g)
		}
	}
	// And the dictionary's are never inside a character.
	chars := bounds(slices.Collect(segment.Graphemes(s)))
	for _, p := range g {
		_, a := slices.BinarySearch(none, p)
		if _, b := slices.BinarySearch(chars, p); !a && !b {
			t.Fatalf("%+q: boundary at %d, inside a character", s, p)
		}
	}
	var b []string
	for w := range segment.WordsOptions([]byte(s), &segment.Options{Dictionary: d}) {
		b = append(b, string(w))
	}
	if !slices.Equal(got, b) {
		t.Fatalf("%+q: string and bytes differ: %q, %q", s, got, b)
	}
}

var sample = []rune("กขคะาำิ่ๆฯຂຄັກ្ខំကခ္င်ျᦀᦁ a1_.'\n\u0301\u200c\u200d\u2060\u00ad😀中\ufffd")

func TestWordsOptionsAnyDictionary(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	ds := []segment.Dictionary{every(1), every(3), hostile(1), hostile(2), dict.Default()}
	for range 3000 {
		var b strings.Builder
		for range r.IntN(40) {
			b.WriteRune(sample[r.IntN(len(sample))])
		}
		for _, d := range ds {
			check(t, b.String(), d)
		}
	}
}

func FuzzWordsOptions(f *testing.F) {
	f.Add("ภาษาไทยง่าย ក្ខាំ ကခ္င်ျ\u200dက", uint8(2))
	f.Add("ก\u0301\u0301\u200c\u200d😀ข\u2060ข", uint8(0))
	f.Fuzz(func(t *testing.T, s string, k uint8) {
		switch k % 3 {
		case 0:
			check(t, s, every(int(k/3)%7+1))
		case 1:
			check(t, s, hostile(uint64(k)))
		default:
			check(t, s, dict.Default())
		}
	})
}

// A run longer than a window gives the breaks of one big window, in
// memory that does not grow with the text, also when no word or no base
// character is found for a whole window.
func TestWordsOptionsLongRun(t *testing.T) {
	n := 200000
	s := strings.Repeat("กข", n/2)
	var longest int
	d := dictFunc(func(dst []int, run []rune) []int {
		longest = max(longest, len(run))
		return every(2)(dst, run)
	})
	pos := 0
	for w := range segment.WordsOptions(s, &segment.Options{Dictionary: d}) {
		if w != "กข" {
			t.Fatalf("segment %q at %d", w, pos)
		}
		pos += len(w)
	}
	if pos != len(s) || longest != sarun.MaxWindow {
		t.Errorf("segments end at %d of %d, longest window %d", pos, len(s), longest)
	}

	allocs := func(s string) float64 {
		return testing.AllocsPerRun(3, func() {
			for range segment.WordsOptions(s, &segment.Options{Dictionary: every(2)}) {
			}
		})
	}
	if a, b := allocs(s[:60000]), allocs(s[:600000]); a != b || a > 40 {
		t.Errorf("%v allocations for a 60 KB run, %v for 600 KB", a, b)
	}

	if got := words(s, every(1<<20)); len(got) != 1 {
		t.Errorf("%d segments in a run with no breaks", len(got))
	}
	marks := "ก" + strings.Repeat("\u0e48", 5000) + "ข"
	if got := words(marks, every(1)); len(got) != 2 || got[1] != "ข" {
		t.Errorf("%d segments around 5000 marks", len(got))
	}
	format := "ก" + strings.Repeat("\u2060", 5000) + "ข"
	if got := words(format, every(1)); len(got) != 2 || got[1] != "ข" {
		t.Errorf("%d segments around 5000 format characters", len(got))
	}
}

// Words longer than a window's margin make windows cut inside words; the
// real dictionary must find the same words as in short text.
func TestWordsOptionsWindowsAgree(t *testing.T) {
	part := []string{"ภาษา", "ประเทศ", "โรงเรียน", "หนังสือ"}
	r := rand.New(rand.NewPCG(3, 4))
	var want []string
	for range 2000 {
		want = append(want, part[r.IntN(len(part))])
	}
	got := words(strings.Join(want, ""), dict.Default())
	if !slices.Equal(got, want) {
		t.Errorf("%d words, want %d", len(got), len(want))
	}
}

// The words of the dictionary's golden files, which ICU 78 made (see
// linebreak/dict/corpus_test.go), come out of WordsOptions too, but for
// breaks inside a grapheme cluster, which ICU makes in a few lines.
func TestWordsOptionsGolden(t *testing.T) {
	dir := filepath.Join("..", "linebreak", "dict", "testdata")
	diffs, err := os.ReadFile(filepath.Join(dir, "known-diffs.txt"))
	if err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{}
	for l := range strings.Lines(string(diffs)) {
		if f := strings.Split(l, "\t"); len(f) == 3 {
			known[f[1]] = true
		}
	}
	for _, code := range []string{"Thai", "Laoo", "Khmr", "Mymr"} {
		f, err := os.Open(filepath.Join(dir, "golden-"+code+".txt.gz"))
		if err != nil {
			t.Fatal(err)
		}
		z, err := gzip.NewReader(f)
		if err != nil {
			t.Fatal(err)
		}
		lines, bad, inside := 0, 0, 0
		sc := bufio.NewScanner(z)
		for sc.Scan() {
			text, idx, ok := strings.Cut(sc.Text(), "\t")
			if !ok {
				t.Fatalf("%s: bad line %q", code, sc.Text())
			}
			lines++
			var want []string
			starts := map[string]bool{}
			c := 0
			for g := range segment.Graphemes(text) {
				starts[strconv.Itoa(c)] = true
				c += utf8.RuneCountInString(g)
			}
			for _, f := range strings.Fields(idx) {
				if starts[f] {
					want = append(want, f)
				} else {
					inside++
				}
			}
			idx = strings.Join(want, " ")
			var got []string
			n := 0
			for w := range segment.WordsOptions(text, &segment.Options{Dictionary: dict.Default()}) {
				if n > 0 {
					got = append(got, strconv.Itoa(n))
				}
				n += utf8.RuneCountInString(w)
			}
			if g := strings.Join(got, " "); g != idx && !known[text] {
				if bad++; bad <= 5 {
					t.Errorf("%s %q: breaks %s, want %s", code, text, g, idx)
				}
			}
		}
		if err := sc.Err(); err != nil {
			t.Fatal(err)
		}
		f.Close()
		if inside > lines/20 {
			t.Errorf("%s: %d breaks inside clusters in %d lines", code, inside, lines)
		}
		if lines < 2000 || bad > 0 {
			t.Errorf("%s: %d of %d lines differ", code, bad, lines)
		}
	}
}

func TestWordsOptionsStopEarly(t *testing.T) {
	for w := range segment.WordsOptions(strings.Repeat("ภาษา", 100), &segment.Options{Dictionary: dict.Default()}) {
		if utf8.RuneCountInString(w) != 4 {
			t.Errorf("first word %q", w)
		}
		break
	}
}
