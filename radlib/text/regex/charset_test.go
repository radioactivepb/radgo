package regex

import (
	"errors"
	"math/rand"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// refSet is a plain model of charSet over a small universe.
type refSet struct {
	in   [300]bool
	strs map[string]bool
}

func (m *refSet) ranges() [][2]rune {
	var out [][2]rune
	for c := 0; c < len(m.in); c++ {
		if !m.in[c] {
			continue
		}
		if n := len(out); n > 0 && out[n-1][1] == rune(c-1) {
			out[n-1][1] = rune(c)
		} else {
			out = append(out, [2]rune{rune(c), rune(c)})
		}
	}
	return out
}

func checkSet(t *testing.T, step int, s *charSet, m *refSet) {
	t.Helper()
	for c := rune(0); c < 300; c++ {
		if s.contains(c) != m.in[c] {
			t.Fatalf("step %d: contains(%d) = %v, want %v", step, c, !m.in[c], m.in[c])
		}
	}
	if s.dirty {
		t.Fatalf("step %d: dirty after contains", step)
	}
	if want := m.ranges(); !slices.Equal(s.r, want) {
		t.Fatalf("step %d: r = %v, want %v", step, s.r, want)
	}
	got := map[string]bool{}
	for _, x := range s.strings {
		got[string(x)] = true
	}
	if len(got) != len(m.strs) {
		t.Fatalf("step %d: strings %q, want %v", step, s.strings, m.strs)
	}
	for k := range m.strs {
		if !got[k] {
			t.Fatalf("step %d: missing string %q", step, k)
		}
	}
}

// Appending ranges and sorting once gives the same sets as sorting after
// every range did, whatever the order of additions and reads.
func TestCharSetLazyNormalize(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	randRange := func() (rune, rune) {
		lo := rune(rng.Intn(290))
		return lo, lo + rune(rng.Intn(10))
	}
	for iter := 0; iter < 300; iter++ {
		s, m := &charSet{}, &refSet{strs: map[string]bool{}}
		for step := 0; step < 200; step++ {
			switch rng.Intn(7) {
			case 0, 1:
				lo, hi := randRange()
				s.addRange(lo, hi)
				for c := lo; c <= hi; c++ {
					m.in[c] = true
				}
			case 2:
				o := &charSet{}
				for k := rng.Intn(5); k > 0; k-- {
					lo, hi := randRange()
					o.addRange(lo, hi) // often dirty
					for c := lo; c <= hi; c++ {
						m.in[c] = true
					}
				}
				for k := rng.Intn(3); k > 0; k-- {
					str := []rune{rune('a' + rng.Intn(3)), rune('a' + rng.Intn(3))}
					o.addString(str)
					m.strs[string(str)] = true
				}
				s.addSet(o)
			case 3:
				str := []rune{rune('a' + rng.Intn(4)), rune('a' + rng.Intn(4))}
				s.addString(str)
				m.strs[string(str)] = true
			case 4:
				c := rune(rng.Intn(300))
				s.addString([]rune{c})
				m.in[c] = true
			case 5:
				s = s.clone()
			case 6:
				checkSet(t, step, s, m)
				// Set operations agree with the model too.
				c := s.complement()
				for x := rune(0); x < 300; x++ {
					if c.contains(x) == m.in[x] {
						t.Fatalf("step %d: complement wrong at %d", step, x)
					}
				}
			}
		}
		checkSet(t, -1, s, m)
	}
}

// Adding the same small set over and over keeps the set small.
func TestCharSetRepeatedAddStaysSmall(t *testing.T) {
	s := &charSet{}
	o := &charSet{r: [][2]rune{{'a', 'a'}, {'c', 'd'}}}
	for i := 0; i < 100000; i++ {
		s.addSet(o)
		s.add('b')
	}
	if len(s.r) > 100 {
		t.Fatalf("len(r) = %d after repeated adds", len(s.r))
	}
	if s.norm(); !slices.Equal(s.r, [][2]rune{{'a', 'd'}}) {
		t.Fatalf("r = %v", s.r)
	}
}

// foldSmall (by member) builds exactly the closure foldAll (by walking
// the whole inverse case map) builds.
func TestFoldSmallMatchesFoldAll(t *testing.T) {
	buildEq()
	rng := rand.New(rand.NewSource(2))
	for _, unicode := range []bool{false, true} {
		inv := legacyInv
		if unicode {
			inv = foldInv
		}
		cs := []rune{0, '0', 'a', 'z', 0xe000, 0x10ffff}
		for target, members := range inv {
			cs = append(cs, target)
			cs = append(cs, members...)
		}
		slices.Sort(cs)
		check := func(s *charSet) {
			t.Helper()
			s.norm()
			got := s.foldSmall(unicode)
			want := foldAll(s.r, unicode)
			if !slices.Equal(got.r, want) {
				t.Fatalf("unicode=%v %v: foldSmall %v, foldAll %v", unicode, s.r, got.r, want)
			}
		}
		for _, c := range cs {
			check(&charSet{r: [][2]rune{{c, c}}})
		}
		for i := 0; i < 300; i++ {
			s := &charSet{}
			for k := rng.Intn(40); k > 0; k-- {
				c := cs[rng.Intn(len(cs))]
				s.addRange(c, c+rune(rng.Intn(3)))
			}
			check(s)
		}
	}
}

// propSet shares its decoded ranges; adding to a returned set must not
// change what later calls return.
func TestPropSetShared(t *testing.T) {
	want := slices.Clone(propSet("gc=Lu").r)
	s := propSet("gc=Lu")
	s.add(0x10FFFF)
	s.add('a')
	s.norm()
	if got := propSet("gc=Lu").r; !slices.Equal(got, want) {
		t.Fatal("propSet cache was written through a returned set")
	}
}

// A closure interned by setMemo is shared: adding to one result must not
// change another.
func TestSetMemoShared(t *testing.T) {
	m := &setMemo{}
	l := propSet("gc=L")
	a := l.foldClosure(true, m)
	want := slices.Clone(a.r)
	if !slices.Equal(want, foldAll(l.r, true)) {
		t.Fatal("memo closure differs from foldAll")
	}
	a.add(0x10FFFF)
	a.norm()
	b := l.foldClosure(true, m)
	if !slices.Equal(b.r, want) {
		t.Fatal("memo entry was written through a returned set")
	}
	m.release()
	if m.folds != nil {
		t.Fatal("release kept the map")
	}
}

func shuffledCJK(n int) []rune {
	rs := make([]rune, n)
	for i := range rs {
		rs[i] = rune(0x4E00 + 2*i)
	}
	rand.New(rand.NewSource(3)).Shuffle(n, func(i, j int) { rs[i], rs[j] = rs[j], rs[i] })
	return rs
}

// Large classes compile in O(n log n): from n/8 to n code points the
// compile time may grow at most as n^1.6, or n^1.8 under -race (see
// linearGrowth). testutil.CheckGrowth measures growth, not time, so a
// slow or busy machine does not fail it. Each built its
// ranges in O(n^2 log n) before (security R2: a 300 KB class took
// 10.8 s, a 200 KB \q class 27.6 s), exponent 2 or more.
func TestLargeClassCompileScales(t *testing.T) {
	const n = 30000 // about 90 KB of UTF-8
	type pats struct{ lit, q, half string }
	build := func(n int) pats {
		rs := shuffledCJK(n)
		var q strings.Builder
		for i := 0; i+1 < len(rs); i += 2 {
			if i > 0 {
				q.WriteByte('|')
			}
			q.WriteRune(rs[i])
			q.WriteRune(rs[i+1])
		}
		return pats{string(rs), q.String(), string(rs[:len(rs)/2])}
	}
	cases := []struct {
		name, flags string
		pat         func(p pats, n int) string
		onig        bool
	}{
		{"class u", "u", func(p pats, n int) string { return "[" + p.lit + "]" }, false},
		{"class", "", func(p pats, n int) string { return "[" + p.lit + "]" }, false},
		{"class iu", "iu", func(p pats, n int) string { return "[" + p.lit + "]" }, false},
		{"class iv", "iv", func(p pats, n int) string { return "[" + p.lit + "]" }, false},
		{"q v", "v", func(p pats, n int) string { return `[\q{` + p.q + `}]` }, false},
		{"q iv", "iv", func(p pats, n int) string { return `[\q{` + p.q + `}]` }, false},
		{"subtract v", "v", func(p pats, n int) string { return "[[" + p.half + "]" + strings.Repeat("--a", n/2) + "]" }, false},
		{"onig", "", func(p pats, n int) string { return "[" + p.lit + "]" }, true},
	}
	compile := func(pat, flags string, onig bool) (*Regexp, error) {
		if onig {
			return CompileOniguruma(pat, OnigOptions{})
		}
		return Compile(pat, flags)
	}
	full := build(n)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			testutil.CheckGrowth(t, n/8, n, linearGrowth(), func(m int) func() {
				pat := c.pat(build(m), m)
				if _, err := compile(pat, c.flags, c.onig); err != nil {
					t.Fatal(err)
				}
				return func() { compile(pat, c.flags, c.onig) }
			})
			if strings.HasPrefix(c.name, "class") || c.onig {
				re, err := compile(c.pat(full, n), c.flags, c.onig)
				if err != nil {
					t.Fatal(err)
				}
				rs := []rune(full.lit)
				if !re.MatchString(string(rs[len(rs)/2])) || re.MatchString(string(rune(0x4E01))) {
					t.Errorf("wrong members")
				}
			}
		})
	}
}

// A property repeated many times under i shares one case-fold closure:
// \p{L} 20,000 times with iu took 18.7 s and kept 784 MiB.
func TestRepeatedPropertyFoldInterned(t *testing.T) {
	const n = 5000
	for _, flags := range []string{"iu", "iv"} {
		pat := strings.Repeat(`\p{L}`, n)
		runtime.GC()
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		start := time.Now()
		re, err := Compile(pat, flags)
		if err != nil {
			t.Fatal(err)
		}
		d := time.Since(start)
		runtime.GC()
		runtime.ReadMemStats(&m1)
		kept := int64(m1.HeapAlloc) - int64(m0.HeapAlloc)
		if kept > 32<<20 {
			t.Errorf("%s: compiled program keeps %d MiB", flags, kept>>20)
		}
		if d > testutil.Scale(10*time.Second) {
			t.Errorf("%s: compile took %v", flags, d)
		}
		if !re.MatchString(strings.Repeat("é", n)) || re.MatchString(strings.Repeat("é", n-1)+"1") {
			t.Errorf("%s: wrong matches", flags)
		}
		runtime.KeepAlive(re)
	}
}

// Set operations in v-mode are unchanged by subtracting the union of the
// operands at once.
func TestSubtractChain(t *testing.T) {
	for _, c := range []struct {
		pat, in string
		want    bool
	}{
		{`[[a-z]--b--[c-e]--\q{x}]`, "a", true},
		{`[[a-z]--b--[c-e]]`, "b", false},
		{`[[a-z]--b--[c-e]]`, "d", false},
		{`[[a-z]--b--[c-e]]`, "f", true},
		{`[\q{ab|cd|e}--\q{ab}--e]`, "cd", true},
		{`[\q{ab|cd|e}--\q{ab}--e]`, "ab", false},
		{`[\q{ab|cd|e}--\q{ab}--e]`, "e", false},
		{`^[\q{AB|cd}--\q{ab}]$`, "AB", true},
	} {
		re, err := Compile(c.pat, "v")
		if err != nil {
			t.Fatalf("%s: %v", c.pat, err)
		}
		if got := re.FindStringIndex(c.in); (got != nil && got[0] == 0 && got[1] == len(c.in)) != c.want {
			t.Errorf("%s on %q: got %v, want full match %v", c.pat, c.in, got, c.want)
		}
	}
	var se *SyntaxError
	if _, err := Compile(`[a--]`, "v"); !errors.As(err, &se) {
		t.Errorf("[a--]: %v, want a SyntaxError", err)
	}
}

// Sets built out of order are normalized while compiling, so concurrent
// matches only read them (run with -race).
func TestConcurrentMatchSetsNormalized(t *testing.T) {
	res := []*Regexp{
		MustCompile(`[zyxa-c\d]+|[qp]x|(a)?(b)?[ba]`, "u"),
		MustCompile(`[zyxa-c\p{L}]+k|[QP]x`, "iu"),
		MustCompile(`[[\q{zz|yy}[ba]]--a]|c`, "iv"),
		MustCompile(`(?:[zyx]|[cba])q`, ""),
	}
	res = append(res, MustCompileOniguruma(`[zyx[cba]&&[^y]]+|[\d\w]q`))
	in := strings.Repeat("ZZ yyq Bx abcq 12 ", 50)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, re := range res {
				re.FindAllStringSubmatchIndex(in, -1)
			}
		}()
	}
	wg.Wait()
}
