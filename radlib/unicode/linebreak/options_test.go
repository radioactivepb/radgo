package linebreak

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/internal/sarun"
)

// everyN breaks an SA run every n runes, whatever the text.
type everyN struct {
	n    int
	runs *[]int // lengths of the runs seen, if not nil
}

func (d everyN) WordBreaks(dst []int, run []rune) []int {
	if d.runs != nil {
		*d.runs = append(*d.runs, len(run))
	}
	for i := d.n; i < len(run); i += d.n {
		dst = append(dst, i)
	}
	return dst
}

// words is a toy dictionary: greedy longest match over a word list,
// one unknown rune at a time when nothing matches.
type words []string

func (w words) WordBreaks(dst []int, run []rune) []int {
	i := 0
	for i < len(run) {
		best := 1
		for _, word := range w {
			wr := []rune(word)
			if len(wr) > best && len(wr) <= len(run)-i && string(run[i:i+len(wr)]) == word {
				best = len(wr)
			}
		}
		i += best
		if i < len(run) {
			dst = append(dst, i)
		}
	}
	return dst
}

// hostile returns indexes that break every promise.
type hostile struct{ seed uint64 }

func (h hostile) WordBreaks(dst []int, run []rune) []int {
	r := rand.New(rand.NewPCG(h.seed, uint64(len(run))))
	for range 3 * len(run) {
		dst = append(dst, r.IntN(len(run)+20)-10)
	}
	return append(dst, -1, 0, len(run), len(run)+1, 1<<30, -1<<31)
}

func segs(s string, o *Options) []string {
	var out []string
	for seg := range SegmentsOptions(s, o) {
		out = append(out, seg.Text)
	}
	return out
}

func TestDictionaryThai(t *testing.T) {
	d := words{"ภาษา", "ไทย", "ง่าย", "นิดเดียว"}
	o := &Options{Dictionary: d}
	got := segs("ภาษาไทยง่ายนิดเดียว (ภาษาไทย) 12 ไทย", o)
	want := []string{"ภาษา", "ไทย", "ง่าย", "นิดเดียว ", "(ภาษา", "ไทย) ", "12 ", "ไทย"}
	if !slices.Equal(got, want) {
		t.Errorf("SegmentsOptions = %q\nwant %q", got, want)
	}
	// Without a dictionary SA text breaks only at spaces.
	got = segs("ภาษาไทยง่ายนิดเดียว ไทย", nil)
	want = []string{"ภาษาไทยง่ายนิดเดียว ", "ไทย"}
	if !slices.Equal(got, want) {
		t.Errorf("SegmentsOptions(nil) = %q, want %q", got, want)
	}
	if got := segs("ภาษาไทย", &Options{}); !slices.Equal(got, []string{"ภาษาไทย"}) {
		t.Errorf("empty Options: %q", got)
	}
	// []byte input gives the same offsets.
	if a, b := BreaksOptions("ภาษาไทยง่าย", o), BreaksOptions([]byte("ภาษาไทยง่าย"), o); !slices.Equal(a, b) {
		t.Errorf("string %v, []byte %v", a, b)
	}
}

func TestDictionaryRunEdges(t *testing.T) {
	var runs []int
	d := everyN{n: 1, runs: &runs}
	o := &Options{Dictionary: d}
	// Runs: Thai with a mark, a Khmer run after a space, a Myanmar run
	// after a digit. A non-SA mark (U+0301) and ZWNJ stay in the run.
	s := "กั\u0301ข ក\u200cខ ၁ကခ"
	BreaksOptions(s, o)
	if want := []int{4, 3, 2}; !slices.Equal(runs, want) {
		t.Errorf("run lengths %v, want %v", runs, want)
	}
	// Every rune boundary inside a run is offered, except before a mark
	// or ZWNJ (class CM): "ก|ั́ข", "ក‌|ខ", "ក|ខ".
	got := segs(s, o)
	want := []string{"กั\u0301", "ข ", "ក\u200c", "ខ ", "၁က", "ခ"}
	if !slices.Equal(got, want) {
		t.Errorf("segments %q, want %q", got, want)
	}
	// A run at the start of the text.
	if got := segs("กข", o); !slices.Equal(got, []string{"ก", "ข"}) {
		t.Errorf("run at start: %q", got)
	}
	// An SA mark after other text attaches to it (LB9) and does not
	// start a run, so WJ and GL keep their no-break rules.
	for _, s := range []string{"\u00a0\u0E31กข", "\u2060\u0E34กข", "a\u0E31กข"} {
		if got, want := BreaksOptions(s, o), Breaks(s); len(got) != 2 || got[0] != len(s)-3 || got[1] != want[len(want)-1] {
			t.Errorf("%q: %v, want a break before ข only", s, got)
		}
	}
	// An SA mark with nothing to attach to (at the start, after a space)
	// is a unit of its own (LB10) and starts the run.
	runs = runs[:0]
	if got := segs("\u0E31กข \u0E31ก", o); !slices.Equal(got, []string{"\u0E31", "ก", "ข ", "\u0E31", "ก"}) || !slices.Equal(runs, []int{3, 2}) {
		t.Errorf("leading marks: %q, runs %v", got, runs)
	}
	// ZWJ: no break before or after it.
	if got := segs("က\u200dခဂ", o); !slices.Equal(got, []string{"က\u200dခ", "ဂ"}) {
		t.Errorf("ZWJ: %q", got)
	}
}

// checkSuperset checks the Dictionary contract the Breaker promises:
// offsets increase, end at len(s), include every default break, and
// never fall before a mark or ZWJ or just after a ZWJ.
func checkSuperset(t *testing.T, s string, o *Options) {
	t.Helper()
	def := Breaks(s)
	got := BreaksOptions(s, o)
	last := 0
	for _, p := range got {
		if p <= last || p > len(s) {
			t.Fatalf("bad break %d after %d in %q", p, last, s)
		}
		last = p
		if p < len(s) {
			r, _ := utf8.DecodeRuneInString(s[p:])
			q, _ := utf8.DecodeLastRuneInString(s[:p])
			// Default rules may break before a mark after a space and
			// so on; only extra breaks are checked here.
			if !slices.Contains(def, p) && (markClass(lookup(r).cl) || lookup(q).cl == clZWJ) {
				t.Fatalf("dictionary break %d before a mark or after ZWJ in %q", p, s)
			}
			// An extra break is only ever between two SA units: the
			// rune after it and the base before it (past its marks)
			// are SA, so no other rule (LB11 WJ, LB12 GL...) is undone.
			if !slices.Contains(def, p) {
				// The base: walk back over marks; a mark with nothing
				// to attach to (start, space, hard break, ZW) is its
				// own base (LB10).
				b := s[:p]
				var base rune = -1
				for len(b) > 0 {
					q, n := utf8.DecodeLastRuneInString(b)
					if c := lookup(q).cl; !markClass(c) {
						if c != clSP && c != clZW && !hard(c) {
							base = q
						}
						break
					}
					base = q
					b = b[:len(b)-n]
				}
				if lookup(r).flags&flagSA == 0 || base < 0 || lookup(base).flags&flagSA == 0 {
					t.Fatalf("dictionary break %d not between SA units in %q", p, s)
				}
			}
		}
	}
	if len(s) > 0 && last != len(s) {
		t.Fatalf("missing final break in %q", s)
	}
	for _, p := range def {
		if !slices.Contains(got, p) {
			t.Fatalf("default break %d missing with dictionary in %q: %v vs %v", p, s, def, got)
		}
	}
	var b strings.Builder
	for seg := range SegmentsOptions(s, o) {
		b.WriteString(seg.Text)
	}
	if b.String() != s {
		t.Fatalf("segments do not join to the input %q", s)
	}
}

// saSample is a mix of SA letters, SA marks, other marks, ZWJ, ZWNJ,
// spaces and punctuation used to build random text.
var saSample = []rune("กขคัิ่์เแะาำๆฯ ຂຄັີເ ក្ខាំ ကခ္င်ျ ᨠᨡ\u0301\u200c\u200d ,.!(0)1-\n\u00a0\u2060a")

func randSA(r *rand.Rand, n int) string {
	var b strings.Builder
	for range n {
		b.WriteRune(saSample[r.IntN(len(saSample))])
	}
	return b.String()
}

func TestDictionarySuperset(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	dicts := []Dictionary{everyN{n: 1}, everyN{n: 3}, words{"กข", "คัิ", "ຂຄັ", "ក្ខ"}, hostile{1}, hostile{2}}
	for i := range 2000 {
		s := randSA(r, r.IntN(60))
		for _, d := range dicts {
			checkSuperset(t, s, &Options{Dictionary: d})
		}
		if i%10 == 0 {
			checkSuperset(t, s, nil)
		}
	}
}

func FuzzBreaksOptions(f *testing.F) {
	f.Add("ภาษาไทยง่าย ក្ខាំ ကခ္င်ျ\u200dက", uint8(2))
	f.Add("ก\u0301\u0301\u200c\u200d ข", uint8(0))
	f.Fuzz(func(t *testing.T, s string, k uint8) {
		var d Dictionary
		switch k % 3 {
		case 0:
			d = everyN{n: 1}
		case 1:
			d = everyN{n: int(k%7) + 1}
		default:
			d = hostile{uint64(k)}
		}
		checkSuperset(t, s, &Options{Dictionary: d})
		if a, b := BreaksOptions(s, &Options{Dictionary: d}), BreaksOptions([]byte(s), &Options{Dictionary: d}); !slices.Equal(a, b) {
			t.Fatalf("string/bytes differ on %q", s)
		}
	})
}

// TestDictionaryLongRun checks the windows on a long SA run: no window
// over sarun.MaxWindow runes, breaks the same as for one big window, and
// memory that does not grow with the text.
func TestDictionaryLongRun(t *testing.T) {
	size := 10 << 20
	if testing.Short() {
		size = 1 << 20
	}
	unit := "กข" // 6 bytes, two base letters
	s := strings.Repeat(unit, size/len(unit))
	var runs []int
	o := &Options{Dictionary: everyN{n: 2, runs: &runs}}
	b := NewBreakerOptions(s, o)
	n, want := 0, 6
	for p, _ := b.Next(); p >= 0; p, _ = b.Next() {
		if p != want {
			t.Fatalf("break %d at %d, want %d", n, p, want)
		}
		n++
		want += 6
	}
	if n != len(s)/6 {
		t.Fatalf("%d breaks, want %d", n, len(s)/6)
	}
	for _, l := range runs {
		if l > sarun.MaxWindow {
			t.Fatalf("window of %d runes", l)
		}
	}
	if w, min := len(runs), len(s)/3/sarun.MaxWindow; w < min || w > 3*min {
		t.Errorf("%d windows for %d runes", w, len(s)/3)
	}

	// Allocations do not grow with the text.
	o = &Options{Dictionary: everyN{n: 2}}
	allocs := func(s string) float64 {
		return testing.AllocsPerRun(3, func() {
			b := NewBreakerOptions(s, o)
			for p, _ := b.Next(); p >= 0; p, _ = b.Next() {
			}
		})
	}
	if a, b := allocs(s[:60000]), allocs(s[:600000]); a != b || a > 40 {
		t.Errorf("%v allocations for a 60 KB run, %v for 600 KB", a, b)
	}
}

// beforeKhoKhai breaks before every ข.
type beforeKhoKhai struct{}

func (beforeKhoKhai) WordBreaks(dst []int, run []rune) []int {
	for i, r := range run {
		if i > 0 && r == 'ข' {
			dst = append(dst, i)
		}
	}
	return dst
}

// A break in the margin of a cut window, with no break kept in the
// window's second half, must not be lost: the next window restarts at
// the margin and finds it again.
func TestDictionaryMargin(t *testing.T) {
	for _, at := range []int{1000, 960, 1023, 1024, 1025, 2000, 2047} {
		r := []rune(strings.Repeat("ก", 3000))
		r[at] = 'ข'
		s := string(r)
		got := BreaksOptions(s, &Options{Dictionary: beforeKhoKhai{}})
		if want := []int{3 * at, len(s)}; !slices.Equal(got, want) {
			t.Errorf("ข at %d: breaks %v, want %v", at, got, want)
		}
	}
}

// A long stretch of non-SA marks around the margin: the next window
// restarts at a mark and the break before ข is still found.
func TestDictionaryMarginMarks(t *testing.T) {
	for _, mark := range []string{"\u0300", "\u0E31", "\u200c"} {
		s := "ก" + strings.Repeat(mark, 999) + "ข" + strings.Repeat("ก", 600)
		at := len("ก" + strings.Repeat(mark, 999))
		got := BreaksOptions(s, &Options{Dictionary: beforeKhoKhai{}})
		if want := []int{at, len(s)}; !slices.Equal(got, want) {
			t.Errorf("%+q marks: breaks %v, want %v", mark, got, want)
		}
		checkSuperset(t, s, &Options{Dictionary: hostile{4}})
	}
}

// A run of marks only, longer than a window, has no base character to
// cut at; the Breaker must still make progress.
func TestDictionaryLongMarks(t *testing.T) {
	s := "ก" + strings.Repeat("\u0E31", 3000) + strings.Repeat("\u200d", 3000) + "ข"
	checkSuperset(t, s, &Options{Dictionary: everyN{n: 1}})
	checkSuperset(t, s, &Options{Dictionary: hostile{3}})
}

func BenchmarkBreaksOptions(b *testing.B) {
	s := strings.Repeat("ภาษาไทยง่ายนิดเดียว ", 50)
	o := &Options{Dictionary: everyN{n: 3}}
	b.SetBytes(int64(len(s)))
	for i := 0; i < b.N; i++ {
		br := NewBreakerOptions(s, o)
		for p, _ := br.Next(); p >= 0; p, _ = br.Next() {
		}
	}
}
