package fuzzy

import (
	"errors"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

func extended(t testing.TB, p string) *Pattern {
	t.Helper()
	return mustCompile(t, p, &Options{Extended: true})
}

func TestExtendedScoresAndPositions(t *testing.T) {
	score := func(pat, cand string) int {
		r, ok := extended(t, pat).Match(cand)
		if !ok {
			t.Fatalf("%q does not match %q", pat, cand)
		}
		return r.Score
	}
	// The sum over the groups; negated terms add nothing; a group gives
	// its first alternative that matches.
	git, pull := score("^git", "git pull"), score("pull$", "git pull")
	for pat, want := range map[string]int{
		"^git pull$":    git + pull,
		"^git pull$ !x": git + pull,
		"nope | ^git":   git,
		"^git | pull$":  git,
		"!nope | pull$": pull,
		"!nope":         0,
		"!pull | ^git":  git,
		"^git$ | pull$": pull,
	} {
		if got := score(pat, "git pull"); got != want {
			t.Errorf("%q: score %d, want %d", pat, got, want)
		}
	}
	// The values the package documentation gives.
	for _, c := range []struct {
		pat, cand string
		want      int
	}{{"'foo'", "x foo y", 98}, {"'foo'", "x foo_bar", 95}, {"'foo'", "a_foo bar", 94}, {"^abc$", " abc ", 88}} {
		if got := score(c.pat, c.cand); got != c.want {
			t.Errorf("%q in %q: %d, want %d", c.pat, c.cand, got, c.want)
		}
	}

	for _, c := range []struct {
		pat, cand string
		want      []int
	}{
		{"go$ ^src !test", "src/main.go", []int{0, 1, 2, 9, 10}},
		{"src src sr", "src/main.go", []int{0, 1, 2}},       // each rune once
		{"'café' ^x", "x café", []int{0, 2, 3, 4, 5}},       // one term accent sensitive
		{"cafe 'é'", "é cafe", []int{0, 3, 4, 5, 6}},        // terms in two modes
		{"!zz | ma", "src/main.go", []int{4, 5}},            // the negated one adds none
		{"fbr | main", "src/main.go", []int{4, 5, 6, 7}},    // only the alternative used
		{"b a", "ab", []int{0, 1}},                          // increasing, whatever the terms' order
		{`main\ go`, "main go", []int{0, 1, 2, 3, 4, 5, 6}}, // an escaped space
	} {
		_, pos, ok := extended(t, c.pat).NewMatcher().MatchPositions(c.cand, nil)
		if !ok || !slices.Equal(pos, c.want) {
			t.Errorf("%q in %q: %v %v, want %v", c.pat, c.cand, pos, ok, c.want)
		}
	}
}

func TestExtendedEmptyAndLimits(t *testing.T) {
	for _, pat := range []string{"", "   ", "!", "^", "'", "! ^ '", "^$"} {
		p := extended(t, pat)
		if r, ok := p.Match("anything"); !p.Empty() || !ok || r.Score != 0 {
			t.Errorf("%q: Empty %v, match %v %v", pat, p.Empty(), r, ok)
		}
	}
	for _, pat := range []string{"$", "|"} {
		p := extended(t, pat)
		if _, ok := p.Match("x" + pat); p.Empty() || !ok {
			t.Errorf("%q: not a literal", pat)
		}
		if _, ok := p.Match("x"); ok {
			t.Errorf("%q matches x", pat)
		}
	}
	_, err := Compile("a b | c", &Options{Extended: true, MaxTerms: 2})
	var le *LimitError
	if !errors.Is(err, ErrTooLarge) || !errors.As(err, &le) || le.Limit != "MaxTerms" || le.Max != 2 || le.Got != 3 {
		t.Errorf("three terms with MaxTerms 2: %v", err)
	}
	if _, err := Compile(strings.Repeat("a ", DefaultMaxTerms+1), &Options{Extended: true}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("default MaxTerms: %v", err)
	}
	if _, err := Compile(strings.Repeat("a ", DefaultMaxTerms+1), &Options{Extended: true, MaxTerms: -1}); err != nil {
		t.Errorf("MaxTerms -1: %v", err)
	}

	// The end of a truncated candidate was not read, so it has no
	// suffix and equals nothing; the other kinds see the part read.
	o := &Options{Extended: true, MaxCandidateBytes: 4}
	for pat, want := range map[string]bool{"abcd$": false, "^abcd$": false, "!abcd$": true, "^abcd": true, "'bc": true} {
		r, ok := mustCompile(t, pat, o).Match("abcdef")
		if ok != want || ok && !r.Truncated {
			t.Errorf("%q in a truncated candidate: %+v %v, want %v", pat, r, ok, want)
		}
	}

	// A fuzzy term over MaxCells falls back and says so.
	r, ok := mustCompile(t, "^a abc", &Options{Extended: true, MaxCells: 1}).Match("a b c")
	if !ok || !r.Greedy {
		t.Errorf("MaxCells 1: %+v %v", r, ok)
	}
}

// A matcher that has grown buffers for one pattern serves another.
func TestExtendedReset(t *testing.T) {
	m := extended(t, "'Ab cd !é").NewMatcher()
	m.Match("Ab cd ef")
	m.Reset(mustCompile(t, "ef", nil))
	if _, pos, ok := m.MatchPositions("Ab cd ef", nil); !ok || !slices.Equal(pos, []int{6, 7}) {
		t.Errorf("after Reset: %v %v", pos, ok)
	}
}

// Whenever Refines says so, what the new pattern matches the old one
// did too.
func TestRefinesExtended(t *testing.T) {
	corpus := readLinesT(t, "testdata/fzf/corpus.txt")
	pieces := []string{"a", "ab", "s", "src", "Sr", "go", "é", "e", "!", "!a", "^", "^s", "'", "'o", "'go'", "$", "o$", "|", "|", " ", " ", " ", `\ `}
	rng := rand.New(rand.NewPCG(1, 2))
	matched := map[string][]bool{}
	matches := func(p *Pattern) []bool {
		if v, ok := matched[p.String()]; ok {
			return v
		}
		m := p.NewMatcher()
		v := make([]bool, len(corpus))
		for i, c := range corpus {
			_, v[i] = m.Match(c)
		}
		matched[p.String()] = v
		return v
	}
	refined := 0
	for range 20000 {
		var a strings.Builder
		for range 1 + rng.IntN(6) {
			a.WriteString(pieces[rng.IntN(len(pieces))])
		}
		b := a.String()
		for range 1 + rng.IntN(3) {
			b += pieces[rng.IntN(len(pieces))]
		}
		prev, p := extended(t, a.String()), extended(t, b)
		if !p.Refines(prev) {
			continue
		}
		refined++
		before, after := matches(prev), matches(p)
		for i := range corpus {
			if after[i] && !before[i] {
				t.Fatalf("%q refines %q, but only it matches %q", b, a.String(), corpus[i])
			}
		}
	}
	if refined < 2000 {
		t.Errorf("only %d refining pairs tried", refined)
	}
}

func TestRefinesExtendedCases(t *testing.T) {
	for _, c := range []struct {
		prev, next string
		want       bool
	}{
		{"ab", "abc", true}, {"ab", "ab c", true}, {"ab c", "ab cd", true},
		{"'ab", "'abc", true}, {"^ab", "^abc", true}, {"a | b", "a | b c", true},
		{"ab$", "abc$", false}, {"!ab", "!abc", false}, {"^ab$", "^abc$", false},
		{"a", "a | b", false}, {"a | b", "a | bc", false}, {"ab", "'abc", false},
		{"ab cd", "abx cd", false}, {"ab", "Abc", false},
	} {
		if got := extended(t, c.next).Refines(extended(t, c.prev)); got != c.want {
			t.Errorf("%q refines %q: %v, want %v", c.next, c.prev, got, c.want)
		}
	}
}
