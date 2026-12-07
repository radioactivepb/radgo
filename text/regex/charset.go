package regex

import (
	"sort"
	"strings"
	"sync"
)

const maxRune = 0x10FFFF

// charSet is a set of code points as sorted, non-overlapping ranges, plus
// (in v-mode) a set of strings of two or more code points.
type charSet struct {
	r       [][2]rune
	strings [][]rune
	mayStr  bool // MayContainStrings, the static check for negated classes
}

func (s *charSet) clone() *charSet {
	c := &charSet{r: append([][2]rune(nil), s.r...), mayStr: s.mayStr}
	for _, str := range s.strings {
		c.strings = append(c.strings, append([]rune(nil), str...))
	}
	return c
}

func (s *charSet) contains(c rune) bool {
	i := sort.Search(len(s.r), func(i int) bool { return s.r[i][1] >= c })
	return i < len(s.r) && s.r[i][0] <= c
}

func (s *charSet) addRange(lo, hi rune) {
	s.r = append(s.r, [2]rune{lo, hi})
	s.normalize()
}

func (s *charSet) add(c rune) { s.addRange(c, c) }

func (s *charSet) addSet(o *charSet) {
	s.r = append(s.r, o.r...)
	s.normalize()
	if len(s.strings) == 0 {
		s.strings = append(s.strings, o.strings...)
	} else {
		have := make(map[string]bool, len(s.strings))
		for _, x := range s.strings {
			have[string(x)] = true
		}
		for _, x := range o.strings {
			if !have[string(x)] {
				have[string(x)] = true
				s.strings = append(s.strings, x)
			}
		}
	}
	s.mayStr = s.mayStr || o.mayStr
}

func (s *charSet) addString(str []rune) {
	if len(str) == 1 {
		s.add(str[0])
		return
	}
	s.mayStr = true
	for _, x := range s.strings {
		if string(x) == string(str) {
			return
		}
	}
	s.strings = append(s.strings, append([]rune(nil), str...))
}

func (s *charSet) hasEmptyString() bool {
	for _, x := range s.strings {
		if len(x) == 0 {
			return true
		}
	}
	return false
}

func (s *charSet) normalize() {
	if len(s.r) < 2 {
		return
	}
	sort.Slice(s.r, func(i, j int) bool { return s.r[i][0] < s.r[j][0] })
	out := s.r[:1]
	for _, x := range s.r[1:] {
		last := &out[len(out)-1]
		if x[0] <= last[1]+1 {
			if x[1] > last[1] {
				last[1] = x[1]
			}
			continue
		}
		out = append(out, x)
	}
	s.r = out
}

// complement returns the code points not in s (strings are dropped).
func (s *charSet) complement() *charSet {
	c := &charSet{}
	next := rune(0)
	for _, x := range s.r {
		if x[0] > next {
			c.r = append(c.r, [2]rune{next, x[0] - 1})
		}
		next = x[1] + 1
	}
	if next <= maxRune {
		c.r = append(c.r, [2]rune{next, maxRune})
	}
	return c
}

func (s *charSet) intersect(o *charSet) *charSet {
	c := &charSet{}
	i, j := 0, 0
	for i < len(s.r) && j < len(o.r) {
		lo := max(s.r[i][0], o.r[j][0])
		hi := min(s.r[i][1], o.r[j][1])
		if lo <= hi {
			c.r = append(c.r, [2]rune{lo, hi})
		}
		if s.r[i][1] < o.r[j][1] {
			i++
		} else {
			j++
		}
	}
	in := stringSet(o.strings)
	for _, a := range s.strings {
		if in[string(a)] {
			c.strings = append(c.strings, a)
		}
	}
	c.mayStr = s.mayStr && o.mayStr
	return c
}

func stringSet(strs [][]rune) map[string]bool {
	m := make(map[string]bool, len(strs))
	for _, x := range strs {
		m[string(x)] = true
	}
	return m
}

func (s *charSet) subtract(o *charSet) *charSet {
	c := s.intersect(o.complement())
	c.strings = nil
	out := stringSet(o.strings)
	for _, a := range s.strings {
		if !out[string(a)] {
			c.strings = append(c.strings, a)
		}
	}
	c.mayStr = s.mayStr
	return c
}

// propSet returns the code points of a generated property ("gc=Lu").
func propSet(key string) *charSet {
	ref, ok := propIndex[key]
	if !ok {
		return nil
	}
	s := &charSet{r: make([][2]rune, ref[1])}
	for i := 0; i < ref[1]; i++ {
		o := (ref[0] + i) * 6
		g := func(o int) rune { return rune(propData[o])<<16 | rune(propData[o+1])<<8 | rune(propData[o+2]) }
		s.r[i] = [2]rune{g(o), g(o + 3)}
	}
	return s
}

func pairSearch(data string, c rune) (rune, bool) {
	n := len(data) / 6
	g := func(o int) rune { return rune(data[o])<<16 | rune(data[o+1])<<8 | rune(data[o+2]) }
	i := sort.Search(n, func(i int) bool { return g(6*i) >= c })
	if i < n && g(6*i) == c {
		return g(6*i + 3), true
	}
	return c, false
}

// simpleFold is scf(c), used for Unicode-mode case-insensitive matching.
func simpleFold(c rune) rune {
	f, _ := pairSearch(foldData, c)
	return f
}

// legacyCanon is the non-Unicode-mode Canonicalize (toUppercase rules).
func legacyCanon(c rune) rune {
	if c < 0x80 {
		if c >= 'a' && c <= 'z' {
			return c - 32
		}
		return c
	}
	u, _ := pairSearch(upperData, c)
	return u
}

// Equivalence classes for case-insensitive class matching: all code
// points with the same canonical value.
var (
	eqOnce    sync.Once
	foldInv   map[rune][]rune
	legacyInv map[rune][]rune
)

func buildEq() {
	eqOnce.Do(func() {
		foldInv = map[rune][]rune{}
		for i := 0; i < len(foldData); i += 6 {
			g := func(o int) rune { return rune(foldData[o])<<16 | rune(foldData[o+1])<<8 | rune(foldData[o+2]) }
			from, to := g(i), g(i+3)
			foldInv[to] = append(foldInv[to], from)
		}
		legacyInv = map[rune][]rune{}
		for c := rune('a'); c <= 'z'; c++ {
			legacyInv[c-32] = append(legacyInv[c-32], c)
		}
		for i := 0; i < len(upperData); i += 6 {
			g := func(o int) rune { return rune(upperData[o])<<16 | rune(upperData[o+1])<<8 | rune(upperData[o+2]) }
			from, to := g(i), g(i+3)
			legacyInv[to] = append(legacyInv[to], from)
		}
	})
}

// equivalents returns the code points other than c whose canonical value
// equals canon(c).
func equivalents(c rune, unicode bool) []rune {
	buildEq()
	var target rune
	var inv map[rune][]rune
	if unicode {
		target, inv = simpleFold(c), foldInv
	} else {
		target, inv = legacyCanon(c), legacyInv
	}
	out := make([]rune, 0, 4)
	if target != c {
		out = append(out, target)
	}
	for _, x := range inv[target] {
		if x != c {
			out = append(out, x)
		}
	}
	return out
}

// foldClosure adds every case equivalent of every member (v-mode with i).
func (s *charSet) foldClosure(unicode bool) *charSet {
	buildEq()
	inv := legacyInv
	if unicode {
		inv = foldInv
	}
	c := s.clone()
	for target, members := range inv {
		hit := s.contains(target)
		for _, m := range members {
			hit = hit || s.contains(m)
		}
		if hit {
			c.r = append(c.r, [2]rune{target, target})
			for _, m := range members {
				c.r = append(c.r, [2]rune{m, m})
			}
		}
	}
	c.normalize()
	return c
}

// foldV applies v-mode MaybeSimpleCaseFolding. Single characters are
// closed under case equivalence (which matches the same input as mapping
// them through scf and keeps complement and set operations exact), and
// strings are mapped through scf.
func (s *charSet) foldV() *charSet {
	strs := s.strings
	c := (&charSet{r: s.r}).foldClosure(true)
	c.mayStr = s.mayStr
	seen := make(map[string]bool, len(strs))
	for _, str := range strs {
		f := make([]rune, len(str))
		for i, r := range str {
			f[i] = simpleFold(r)
		}
		if len(f) == 1 {
			c.add(f[0])
		} else if k := string(f); !seen[k] {
			seen[k] = true
			c.strings = append(c.strings, f)
		}
	}
	return c
}

var (
	strPropMu    sync.Mutex
	strPropCache = map[string]*charSet{}
)

// stringPropSet returns a property of strings (RGI_Emoji and its parts),
// or nil if name is not one.
func stringPropSet(name string) *charSet {
	names := []string{name}
	if name == "RGI_Emoji" {
		names = names[:0]
		for n := range strIndex {
			names = append(names, n)
		}
	} else if _, ok := strIndex[name]; !ok {
		return nil
	}
	strPropMu.Lock()
	defer strPropMu.Unlock()
	if s := strPropCache[name]; s != nil {
		return s.clone()
	}
	s := &charSet{mayStr: true}
	for _, n := range names {
		s.r = append(s.r, propSet("str="+n).r...)
		span := strIndex[n]
		for seq := range strings.SplitSeq(strData[span[0]:span[1]], "\n") {
			s.strings = append(s.strings, []rune(seq))
		}
	}
	s.normalize()
	strPropCache[name] = s
	return s.clone()
}
