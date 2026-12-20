package fuzzy

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"git.radon.win/radon/radlib-go/v2/unicode/norm"
)

func mustCompile(t testing.TB, p string, o *Options) *Pattern {
	t.Helper()
	pat, err := Compile(p, o)
	if err != nil {
		t.Fatal(err)
	}
	return pat
}

func TestCompileErrors(t *testing.T) {
	_, err := Compile(strings.Repeat("a", DefaultMaxPatternRunes+1), nil)
	var le *LimitError
	if !errors.Is(err, ErrTooLarge) || !errors.As(err, &le) || le.Limit != "MaxPatternRunes" || le.Max != DefaultMaxPatternRunes {
		t.Errorf("long pattern: %v", err)
	}
	if _, err := Compile(strings.Repeat("é", 10), &Options{MaxPatternRunes: 10}); err != nil {
		t.Errorf("10 runes with limit 10: %v", err)
	}
	for _, o := range []*Options{
		{Case: 3}, {Case: -1}, {Diacritics: 3}, {Scheme: 3},
		{Tiebreak: []Tiebreak{0}}, {Tiebreak: []Tiebreak{ByIndex, ByLength}},
		{Tiebreak: []Tiebreak{ByLength, ByLength}},
		{Tiebreak: []Tiebreak{ByLength, ByBegin, ByEnd, ByChunk}},
	} {
		if _, err := Compile("a", o); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("%+v: %v, want ErrInvalidOption", o, err)
		}
	}
	if _, err := Compile("a", &Options{Tiebreak: []Tiebreak{ByLength, ByBegin, ByEnd, ByIndex}}); err != nil {
		t.Errorf("three tie-breaks and ByIndex: %v", err)
	}
	if _, err := Compile("a b", &Options{Extended: true}); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("Extended: %v, want ErrUnsupported", err)
	}
	if _, err := WithinDistance("a", "b", 1, false); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("WithinDistance: %v, want ErrUnsupported", err)
	}
}

func TestCompileCopiesOptions(t *testing.T) {
	o := &Options{Tiebreak: []Tiebreak{ByBegin}}
	p := mustCompile(t, "ab", o)
	o.Tiebreak[0] = ByEnd
	o.Scheme = SchemePath
	if p.opt.Tiebreak[0] != ByBegin || p.opt.Scheme != SchemeDefault {
		t.Error("Compile kept a reference to its options")
	}
}

func TestMatchModes(t *testing.T) {
	tests := []struct {
		pat, cand string
		opt       *Options
		want      bool
	}{
		{"abc", "ABC", nil, true},
		{"Abc", "abc", nil, false}, // smart case: upper-case pattern
		{"Abc", "xAbc", nil, true},
		{"abc", "ABC", &Options{Case: CaseRespect}, false},
		{"ABC", "abc", &Options{Case: CaseIgnore}, true},
		{"cafe", "café", nil, true},
		{"cafe", "café", nil, true}, // NFD candidate
		{"café", "cafe", nil, false}, // smart diacritics: accent typed
		{"café", "café", nil, true},
		{"café", "café", nil, true}, // NFC comparison in respect mode
		{"cafe", "café", &Options{Diacritics: DiacriticsRespect}, false},
		{"e", "café", &Options{Diacritics: DiacriticsRespect}, false},
		{"strasse", "Straße", nil, true},
		{"lodz", "Łódź", nil, true},
		{"oresund", "Øresund", nil, true},
		{"full", "ｆｕｌｌ", nil, true},
		{"finance", "ﬁnance", nil, true},
		{"σισυφος", "ΣΊΣΥΦΟΣ", nil, true},
		{"k", "K", nil, true}, // Kelvin sign
		{"\xff", "a\xffb", nil, true},
		{"\xff", "aÿb", nil, false},
		{"�", "a\xffb", nil, false},
		{"", "anything", nil, true},
		{"abc", "", nil, false},
		{"zz", "z", nil, false},
	}
	for _, tt := range tests {
		p := mustCompile(t, tt.pat, tt.opt)
		if _, ok := p.Match(tt.cand); ok != tt.want {
			t.Errorf("%q in %q (%+v): %v, want %v", tt.pat, tt.cand, tt.opt, ok, tt.want)
		}
	}
}

func TestPositions(t *testing.T) {
	tests := []struct {
		pat, cand string
		opt       *Options
		want      []int
	}{
		{"fbr", "FooBar.go", nil, []int{0, 3, 5}},
		{"ss", "Straße", &Options{Case: CaseIgnore, Diacritics: DiacriticsFold}, []int{0, 4}}, // the word start wins
		{"ass", "Straße", &Options{Diacritics: DiacriticsFold}, []int{3, 4}},                  // ß gives one offset
		{"e", "café", nil, []int{3}},
		{"é", "café", nil, []int{3}}, // composed segment starts at the e
		{"oo", "foo", &Options{Exact: true}, []int{1, 2}},
	}
	for _, tt := range tests {
		p := mustCompile(t, tt.pat, tt.opt)
		_, got, ok := p.NewMatcher().MatchPositions(tt.cand, []int{-1})
		if !ok || !slices.Equal(got[1:], tt.want) || got[0] != -1 {
			t.Errorf("%q in %q: %v %v, want [-1 %v]", tt.pat, tt.cand, got, ok, tt.want)
		}
	}
	// No match returns pos unchanged.
	p := mustCompile(t, "zz", nil)
	in := []int{7}
	if _, got, ok := p.NewMatcher().MatchPositions("abc", in); ok || !slices.Equal(got, in) {
		t.Errorf("no match: %v %v", got, ok)
	}
}

func TestExactOption(t *testing.T) {
	p := mustCompile(t, "pull", &Options{Exact: true})
	if _, ok := p.Match("p u l l"); ok {
		t.Error("exact term matched a subsequence")
	}
	r, ok := p.Match("git pull")
	if !ok || r.Score != 114 { // checked against fzf v0.65.0
		t.Errorf("exact pull in git pull: %v %v, want 114", r, ok)
	}
}

func TestLimitsFlags(t *testing.T) {
	long := strings.Repeat("x", 100) + "abc"
	p := mustCompile(t, "abc", &Options{MaxCandidateBytes: 50})
	if r, ok := p.Match(long); ok || r.Truncated {
		// no match: Result is zero
		t.Errorf("match beyond MaxCandidateBytes: %v %v", r, ok)
	}
	p = mustCompile(t, "x", &Options{MaxCandidateBytes: 50})
	if r, ok := p.Match(long); !ok || !r.Truncated {
		t.Errorf("Truncated not set: %v %v", r, ok)
	}
	// Truncation never splits a rune.
	p = mustCompile(t, "é", &Options{MaxCandidateBytes: 3})
	if _, ok := p.Match("aéx"); !ok {
		t.Error("é within 3 bytes not found")
	}
	if _, ok := p.Match("aaé"); ok {
		t.Error("é split by the limit matched")
	}
	// Folded runes are capped too: ß folds to two runes.
	p = mustCompile(t, "ssx", &Options{MaxCandidateBytes: 4, Diacritics: DiacriticsFold})
	if r, ok := p.Match("ßßx"); ok || r.Truncated {
		t.Errorf("ssx in ßßx with 4-rune cap: %v %v", r, ok)
	}
	p = mustCompile(t, "abc", &Options{MaxCells: 10})
	r, ok := p.Match("a-b-c-d-e")
	if !ok || !r.Greedy {
		t.Errorf("Greedy not set: %v %v", r, ok)
	}
	p = mustCompile(t, strings.Repeat("a", 1001), &Options{MaxPatternRunes: 2000})
	if r, ok := p.Match(strings.Repeat("a", 1001)); !ok || !r.Greedy {
		t.Errorf("long term not greedy: %v %v", r, ok)
	}
}

func TestEmpty(t *testing.T) {
	p := mustCompile(t, "", nil)
	if !p.Empty() {
		t.Error("empty pattern not Empty")
	}
	if mustCompile(t, " ", nil).Empty() {
		t.Error("space is a pattern when not extended")
	}
	hits, err := p.NewMatcher().Rank([]string{"b", "a", "c"}, nil)
	if err != nil || len(hits) != 3 || hits[0].Index != 0 || hits[2].Index != 2 {
		t.Errorf("empty rank: %v %v", hits, err)
	}
	_, pos, ok := p.NewMatcher().MatchPositions("abc", nil)
	if !ok || len(pos) != 0 {
		t.Errorf("empty positions: %v %v", pos, ok)
	}
}

func TestRefines(t *testing.T) {
	al, alp := mustCompile(t, "al", nil), mustCompile(t, "alp", nil)
	if !alp.Refines(al) || al.Refines(alp) || alp.Refines(nil) {
		t.Error("prefix refinement")
	}
	if !alp.Refines(mustCompile(t, "", nil)) {
		t.Error("everything refines the empty pattern")
	}
	if mustCompile(t, "alP", nil).Refines(al) {
		t.Error("smart case change must not refine")
	}
	if mustCompile(t, "alp", &Options{Scheme: SchemePath}).Refines(al) {
		t.Error("different options must not refine")
	}
	if mustCompile(t, "cafè", nil).Refines(mustCompile(t, "caf", nil)) {
		t.Error("diacritic mode change must not refine")
	}
}

func TestRank(t *testing.T) {
	names := []string{"xbc", "abc", "a_b_c", "zzz", "aXbXc", "abcd"}
	m := mustCompile(t, "abc", nil).NewMatcher()
	all, err := m.Rank(names, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 4 || all[0].Index != 1 || all[1].Index != 5 {
		t.Errorf("rank: %+v", all)
	}
	for k := 1; k <= 5; k++ {
		top, _ := m.Rank(names, &RankOptions{Limit: k})
		if !slices.Equal(top, all[:min(k, len(all))]) {
			t.Errorf("Limit %d: %+v, want prefix of %+v", k, top, all)
		}
	}
	if h, err := m.Rank(names, &RankOptions{Limit: -1}); err != nil || len(h) != 0 {
		t.Errorf("negative limit: %v %v", h, err)
	}
	if _, err := m.Rank(names, &RankOptions{Tiebreak: []Tiebreak{ByIndex, ByLength}}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("bad tie-break: %v", err)
	}
	idx, _ := m.Rank(names, &RankOptions{Tiebreak: []Tiebreak{ByIndex}})
	for i := 1; i < len(idx); i++ {
		if idx[i-1].Score == idx[i].Score && idx[i-1].Index > idx[i].Index {
			t.Errorf("ByIndex order: %+v", idx)
		}
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("RankFunc with nil func did not panic")
			}
		}()
		m.RankFunc(1, nil, nil)
	}()
	if h, err := m.RankFunc(0, nil, nil); err != nil || len(h) != 0 {
		t.Errorf("RankFunc(0): %v %v", h, err)
	}
}

func TestPatternMatchConcurrent(t *testing.T) {
	p := mustCompile(t, "fbr", nil)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				if r, ok := p.Match("FooBar.go"); !ok || r.Score != 68 {
					t.Errorf("concurrent Match: %v %v", r, ok)
					return
				}
			}
		}()
	}
	wg.Wait()
}

func TestAppendSpans(t *testing.T) {
	tests := []struct {
		s    string
		pos  []int
		want []Span
	}{
		{"abc", []int{0, 1}, []Span{{0, 2}}},
		{"abc", []int{0, 2}, []Span{{0, 1}, {2, 3}}},
		{"éx", []int{0}, []Span{{0, 3}}},        // accent stays with its letter
		{"a👍🏽b", []int{1}, []Span{{1, 9}}},       // emoji with skin tone
		{"aéb", []int{1, 2, 99}, []Span{{1, 3}}}, // not a rune start, out of range
		{"aéb", []int{3, 0}, []Span{{3, 4}}},     // not increasing
		{"abc", nil, nil},
	}
	for _, tt := range tests {
		got := AppendSpans(nil, tt.s, tt.pos)
		if !slices.Equal(got, tt.want) {
			t.Errorf("AppendSpans(%q, %v) = %v, want %v", tt.s, tt.pos, got, tt.want)
		}
	}
	dst := []Span{{100, 101}}
	if got := AppendSpans(dst, "ab", []int{0}); len(got) != 2 || got[0] != (Span{100, 101}) {
		t.Errorf("append to dst: %v", got)
	}
}

// checkMatch checks the invariants of one match.
func checkMatch(t *testing.T, p *Pattern, m *Matcher, cand string) {
	r1, ok1 := m.Match(cand)
	r2, pos, ok2 := m.MatchPositions(cand, nil)
	if ok1 != ok2 || r1 != r2 {
		t.Fatalf("%q in %q: Match %v %v, MatchPositions %v %v", p.src, cand, r1, ok1, r2, ok2)
	}
	if r1.Score < 0 || r1.Score > 65535 {
		t.Fatalf("score %d out of range", r1.Score)
	}
	starts := map[int]bool{}
	for i := 0; i < len(cand); {
		starts[i] = true
		_, n := utf8.DecodeRuneInString(cand[i:])
		i += n
	}
	prev := -1
	for _, o := range pos {
		if o <= prev || !starts[o] {
			t.Fatalf("%q in %q: bad positions %v", p.src, cand, pos)
		}
		prev = o
	}
	sp := AppendSpans(nil, cand, pos)
	end := -1
	for _, s := range sp {
		if s.Start <= end || s.End <= s.Start || s.End > len(cand) {
			t.Fatalf("bad spans %v", sp)
		}
		end = s.End
	}
	if len(pos) > 0 && len(sp) == 0 {
		t.Fatalf("%q in %q: positions %v gave no spans", p.src, cand, pos)
	}
}

func TestProperties(t *testing.T) {
	corpus := readLinesT(t, "testdata/fzf/corpus.txt")
	for _, src := range []string{"fbr", "og", "a", "cfg", "café", "ss", "ε", "Ab", "/", "aaab"} {
		for _, o := range []*Options{nil, {Scheme: SchemePath}, {Diacritics: DiacriticsFold, Case: CaseIgnore}, {Exact: true}, {MaxCells: 16}} {
			p := mustCompile(t, src, o)
			m := p.NewMatcher()
			// Every prefix of a matching fuzzy pattern matches.
			for _, c := range corpus {
				checkMatch(t, p, m, c)
				if _, ok := m.Match(c); ok && !p.opt.Exact {
					for k := range src {
						if k == 0 {
							continue
						}
						q := mustCompile(t, src[:k], o)
						if !p.Refines(q) {
							continue
						}
						if _, ok := q.Match(c); !ok {
							t.Errorf("%q matches %q but its prefix %q does not", src, c, src[:k])
						}
					}
				}
			}
		}
	}
}

func FuzzCompile(f *testing.F) {
	f.Add("fbr", uint8(0))
	f.Add(strings.Repeat("ﷺ", 20), uint8(5))
	f.Add("\xff\xfe", uint8(0x3f))
	f.Fuzz(func(t *testing.T, src string, bits uint8) {
		o := optionsFromBits(bits)
		p, err := Compile(src, o)
		if err != nil {
			if !errors.Is(err, ErrTooLarge) && !errors.Is(err, ErrInvalidOption) {
				t.Fatalf("unexpected error %v", err)
			}
			return
		}
		if p.String() != src {
			t.Fatalf("String() = %q, want %q", p.String(), src)
		}
	})
}

func optionsFromBits(b uint8) *Options {
	return &Options{
		Case:              Case(b % 3),
		Diacritics:        Diacritics(b / 3 % 3),
		Scheme:            Scheme(b / 9 % 3),
		Exact:             b&0x40 != 0,
		MaxCandidateBytes: int(b>>7) * 64,
		MaxPatternRunes:   64,
	}
}

func FuzzMatch(f *testing.F) {
	for _, s := range []string{"FooBar.go", "Configuración global", "a\xffb", strings.Repeat("ﷺ", 30), strings.Repeat("a", 200) + "b", "é́́"} {
		f.Add("fb", s, uint8(0))
		f.Add("a", s, uint8(0xC5))
	}
	f.Fuzz(func(t *testing.T, src, cand string, bits uint8) {
		o := optionsFromBits(bits)
		p, err := Compile(src, o)
		if err != nil {
			return
		}
		m := p.NewMatcher()
		checkMatch(t, p, m, cand)
		if _, err := m.Rank([]string{cand, src}, &RankOptions{Tiebreak: []Tiebreak{ByChunk, ByEnd, ByPathname}}); err != nil {
			t.Fatal(err)
		}
	})
}

// TestComposesBackward checks composesBackward's list against the
// whole of Unicode: every starter that appears after the first place of
// a canonical decomposition must be listed (Hangul is algorithmic).
func TestComposesBackward(t *testing.T) {
	for r := rune(0); r <= utf8.MaxRune; r++ {
		if r >= 0xAC00 && r <= 0xD7A3 {
			continue
		}
		for i, x := range norm.Decomposition(r, false) {
			if i > 0 && norm.CombiningClass(x) == 0 && !composesBackward(x) {
				t.Errorf("U+%04X (in the decomposition of U+%04X) is missing", x, r)
			}
		}
	}
}

// TestNegativeLimits checks the project rule for limits: zero means the
// default and a negative value means no limit (issue #179 W2).
func TestNegativeLimits(t *testing.T) {
	long := strings.Repeat("a", DefaultMaxPatternRunes+1)
	if _, err := Compile(long, &Options{MaxPatternRunes: -1}); err != nil {
		t.Errorf("MaxPatternRunes -1: %v", err)
	}
	if _, err := Compile(long, &Options{MaxPatternRunes: 0}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxPatternRunes 0: %v, want ErrTooLarge", err)
	}
	cand := strings.Repeat("x", DefaultMaxCandidateBytes) + "abc"
	if _, ok := mustCompile(t, "abc", nil).Match(cand); ok {
		t.Error("default MaxCandidateBytes: matched past the limit")
	}
	r, ok := mustCompile(t, "abc", &Options{MaxCandidateBytes: -1, MaxCells: -1}).Match(cand)
	if !ok || r.Truncated || r.Greedy {
		t.Errorf("no limits: %+v %v, want an untruncated table match", r, ok)
	}
	r, ok = mustCompile(t, "abc", &Options{MaxCandidateBytes: -1}).Match(cand)
	if !ok || r.Truncated || !r.Greedy {
		t.Errorf("default MaxCells: %+v %v, want a greedy match", r, ok)
	}
}

// TestCellsOverflow is issue #179 W4: with MaxCandidateBytes raised,
// term runes × candidate runes passed 2^31 and wrapped on 32-bit
// systems, so the table algorithm ran and its table size wrapped too
// and panicked. Run it with GOARCH=386.
func TestCellsOverflow(t *testing.T) {
	if testing.Short() {
		t.Skip("5 MiB candidate")
	}
	cellLimits := []int{0}
	if strconv.IntSize == 32 {
		// No limit still cannot address a table over MaxInt cells.
		// (On 64-bit systems it would build a 2.7-gigacell table.)
		cellLimits = append(cellLimits, -1)
	}
	for _, cells := range cellLimits {
		p := mustCompile(t, strings.Repeat("a", 512), &Options{MaxCandidateBytes: 5 << 20, MaxCells: cells})
		r, ok := p.Match(strings.Repeat("a", 5<<20))
		if !ok || !r.Greedy {
			t.Errorf("MaxCells %d: %+v %v, want a greedy match", cells, r, ok)
		}
	}
}
