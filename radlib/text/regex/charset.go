package regex

import (
	"slices"
	"sort"
	"strings"
	"sync"
)

const maxRune = 0x10FFFF

// charSet is a set of code points as sorted, non-overlapping ranges, plus
// (in v-mode) a set of strings of two or more code points.
//
// Building a class appends ranges and sorts them once (norm), so a class
// of n ranges costs O(n log n), not a sort per range. A set reachable from
// a compiled program is never dirty: compiling reads every set it keeps
// (charTest, guard, newPrefilter), which normalizes it, so matching only
// reads. Slices of a set may be shared with other sets (propSet, setMemo,
// prefilter); they are clipped or cloned before anything appends to them,
// and a set only sorts in place after an append gave it its own array.
type charSet struct {
	r       [][2]rune
	strings [][]rune
	mayStr  bool // MayContainStrings, the static check for negated classes
	// dirty: r may be unsorted, overlapping or adjacent; norm fixes it.
	dirty bool
	// clean is len(r) when r was last known normalized. Appends normalize
	// again once r doubles past it, so adding the same ranges over and
	// over (firstOf over (a)?(a)?...) does not grow r without bound.
	clean int
	// seen indexes strings for addString and addSet once they need it. When
	// non-nil it holds exactly the members of strings; code that appends to
	// strings directly does so only on a new set, while seen is nil.
	seen map[string]struct{}
}

func (s *charSet) clone() *charSet {
	c := &charSet{r: append([][2]rune(nil), s.r...), mayStr: s.mayStr, dirty: s.dirty}
	for _, str := range s.strings {
		c.strings = append(c.strings, append([]rune(nil), str...))
	}
	return c
}

func (s *charSet) contains(c rune) bool {
	s.norm()
	i := sort.Search(len(s.r), func(i int) bool { return s.r[i][1] >= c })
	return i < len(s.r) && s.r[i][0] <= c
}

func (s *charSet) addRange(lo, hi rune) {
	if n := len(s.r); n > 0 && lo <= s.r[n-1][1]+1 {
		s.dirty = true
	}
	s.r = append(s.r, [2]rune{lo, hi})
	s.appended()
}

// appended keeps r from growing much past its normalized size.
func (s *charSet) appended() {
	if !s.dirty {
		s.clean = len(s.r)
	} else if len(s.r) > 2*s.clean+16 {
		s.normalize()
	}
}

func (s *charSet) add(c rune) { s.addRange(c, c) }

func (s *charSet) addSet(o *charSet) {
	if len(o.r) > 0 {
		if n := len(s.r); o.dirty || n > 0 && o.r[0][0] <= s.r[n-1][1]+1 {
			s.dirty = true
		}
		s.r = append(s.r, o.r...)
		s.appended()
	}
	if len(s.strings) == 0 && s.seen == nil {
		s.strings = append(s.strings, o.strings...)
	} else {
		s.index()
		for _, x := range o.strings {
			if _, ok := s.seen[string(x)]; !ok {
				s.seen[string(x)] = struct{}{}
				s.strings = append(s.strings, x)
			}
		}
	}
	s.mayStr = s.mayStr || o.mayStr
}

// index builds seen from strings if it is not built yet.
func (s *charSet) index() {
	if s.seen != nil {
		return
	}
	s.seen = make(map[string]struct{}, len(s.strings))
	for _, x := range s.strings {
		s.seen[string(x)] = struct{}{}
	}
}

func (s *charSet) addString(str []rune) {
	if len(str) == 1 {
		s.add(str[0])
		return
	}
	s.mayStr = true
	s.index()
	if _, ok := s.seen[string(str)]; ok {
		return
	}
	s.seen[string(str)] = struct{}{}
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

// norm normalizes r if ranges were appended out of order since the last
// normalize.
func (s *charSet) norm() {
	if s.dirty {
		s.normalize()
	}
}

// normalize sorts and merges r. It writes r in place only when r is not
// sorted already, which only an append (and so an array of its own) can
// cause.
func (s *charSet) normalize() {
	s.dirty = false
	defer func() { s.clean = len(s.r) }()
	if len(s.r) < 2 {
		return
	}
	sorted := true
	for i := 1; i < len(s.r); i++ {
		if s.r[i][0] <= s.r[i-1][1]+1 {
			sorted = false
			break
		}
	}
	if sorted {
		return
	}
	slices.SortFunc(s.r, func(a, b [2]rune) int { return int(a[0]) - int(b[0]) })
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
	if cap(out) > 2*len(out)+16 {
		// Merging left most of the array unused (a class of many
		// overlapping ranges, a case-fold closure): do not keep it alive.
		out = slices.Clip(slices.Clone(out))
	}
	s.r = out
}

// complement returns the code points not in s (strings are dropped).
func (s *charSet) complement() *charSet {
	s.norm()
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
	s.norm()
	o.norm()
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

// propCache holds decoded property ranges by key (bounded by the
// number of generated properties). Entries are shared and never written.
var propCache sync.Map // string -> [][2]rune

// propSet returns the code points of a generated property ("gc=Lu"). The
// ranges are decoded once and shared: the slice is clipped, so adding to
// the returned set copies it first.
func propSet(key string) *charSet {
	if r, ok := propCache.Load(key); ok {
		r := r.([][2]rune)
		return &charSet{r: r[:len(r):len(r)]}
	}
	ref, ok := propIndex[key]
	if !ok {
		return nil
	}
	r := make([][2]rune, ref[1])
	for i := 0; i < ref[1]; i++ {
		o := (ref[0] + i) * 6
		g := func(o int) rune { return rune(propData[o])<<16 | rune(propData[o+1])<<8 | rune(propData[o+2]) }
		r[i] = [2]rune{g(o), g(o + 3)}
	}
	propCache.Store(key, r)
	return &charSet{r: r[:len(r):len(r)]}
}

// caseMap is a pair table (foldData, upperData) as a two-level lookup,
// so that a case fold at match time is two loads instead of a binary
// search over the packed pairs (security R6: a fold per character tested
// made a step of a case-insensitive class cost 100 to 190 ns). Pages of
// 256 code points that hold no pair share no storage; foldData and
// upperData touch 27 and 20 pages, about 50 KB together.
type caseMap struct {
	page [(maxRune >> 8) + 1]uint8 // 1 + index into to, or 0
	to   [][256]rune               // the mapped value, or 0 for c itself
}

func newCaseMap(data string) *caseMap {
	m := &caseMap{}
	g := func(o int) rune { return rune(data[o])<<16 | rune(data[o+1])<<8 | rune(data[o+2]) }
	for i := 0; i < len(data); i += 6 {
		from, to := g(i), g(i+3)
		p := &m.page[from>>8]
		if *p == 0 {
			m.to = append(m.to, [256]rune{})
			*p = uint8(len(m.to))
		}
		m.to[*p-1][from&0xff] = to
	}
	return m
}

func (m *caseMap) get(c rune) rune {
	if uint32(c) > maxRune {
		return c
	}
	if p := m.page[c>>8]; p != 0 {
		if t := m.to[p-1][c&0xff]; t != 0 {
			return t
		}
	}
	return c
}

var (
	caseOnce          sync.Once
	foldMap, upperMap *caseMap
)

func caseMaps() {
	caseOnce.Do(func() {
		foldMap, upperMap = newCaseMap(foldData), newCaseMap(upperData)
	})
}

// simpleFold is scf(c), used for Unicode-mode case-insensitive matching.
func simpleFold(c rune) rune {
	if c < 0x80 {
		if c >= 'A' && c <= 'Z' {
			return c + 32
		}
		return c
	}
	caseMaps()
	return foldMap.get(c)
}

// legacyCanon is the non-Unicode-mode Canonicalize (toUppercase rules).
func legacyCanon(c rune) rune {
	if c < 0x80 {
		if c >= 'a' && c <= 'z' {
			return c - 32
		}
		return c
	}
	caseMaps()
	return upperMap.get(c)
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

// smallFold is the size, in code points, up to which foldClosure looks
// up the equivalents of each member instead of walking the whole
// inverse case map.
const smallFold = 256

// size returns the number of code points in s, or limit+1 once it
// passes limit.
func (s *charSet) size(limit int) int {
	n := 0
	for _, x := range s.r {
		n += int(x[1]-x[0]) + 1
		if n > limit {
			return limit + 1
		}
	}
	return n
}

// foldClosure adds every case equivalent of every member (v-mode with i,
// and case-insensitive u-mode classes). m interns results for large sets
// within one compile; nil computes them afresh. The result may share
// arrays with other sets (clipped, so adding to it copies).
func (s *charSet) foldClosure(unicode bool, m *setMemo) *charSet {
	s.norm()
	if s.size(smallFold) <= smallFold {
		return s.foldSmall(unicode)
	}
	r := m.fold(s.r, unicode)
	c := &charSet{r: r[:len(r):len(r)], mayStr: s.mayStr}
	for _, str := range s.strings {
		c.strings = append(c.strings, append([]rune(nil), str...))
	}
	return c
}

// foldSmall is foldClosure by member. A code point c joins the class of
// canon(c) (inv[canon(c)] and canon(c) itself), and, if c is a canonical
// value, the class of c; that is exactly the classes foldAll hits.
func (s *charSet) foldSmall(unicode bool) *charSet {
	buildEq()
	inv, canon := legacyInv, legacyCanon
	if unicode {
		inv, canon = foldInv, simpleFold
	}
	c := s.clone()
	for _, x := range s.r {
		for ch := x[0]; ch <= x[1]; ch++ {
			t := canon(ch)
			c.add(t)
			for _, e := range inv[t] {
				c.add(e)
			}
			for _, e := range inv[ch] {
				c.add(e)
			}
		}
	}
	c.normalize()
	return c
}

// foldAll returns the ranges of r closed under case equivalence, by
// walking the whole inverse case map. r must be normalized.
func foldAll(r [][2]rune, unicode bool) [][2]rune {
	buildEq()
	inv := legacyInv
	if unicode {
		inv = foldInv
	}
	s := &charSet{r: r}
	c := &charSet{r: append([][2]rune(nil), r...)}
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
	return c.r
}

// setMemo interns case-fold closures of large sets within one compile, so
// that a pattern repeating a class or property (\p{L} 20,000 times with
// iu) computes and keeps one closure, not one per use. Not safe for
// concurrent use; release drops the map once compiling is done.
type setMemo struct {
	folds  map[string][][2]rune
	firsts map[firstKey]firstInfo // see firstOf
}

func (m *setMemo) fold(r [][2]rune, unicode bool) [][2]rune {
	if m == nil {
		return foldAll(r, unicode)
	}
	k := make([]byte, 1, 1+6*len(r))
	if unicode {
		k[0] = 1
	}
	for _, x := range r {
		k = append(k, byte(x[0]>>16), byte(x[0]>>8), byte(x[0]), byte(x[1]>>16), byte(x[1]>>8), byte(x[1]))
	}
	if f, ok := m.folds[string(k)]; ok {
		return f
	}
	f := foldAll(r, unicode)
	if m.folds == nil {
		m.folds = map[string][][2]rune{}
	}
	m.folds[string(k)] = f
	return f
}

func (m *setMemo) release() {
	if m != nil {
		m.folds = nil
		m.firsts = nil
	}
}

// foldV applies v-mode MaybeSimpleCaseFolding. Single characters are
// closed under case equivalence (which matches the same input as mapping
// them through scf and keeps complement and set operations exact), and
// strings are mapped through scf.
func (s *charSet) foldV(m *setMemo) *charSet {
	s.norm()
	strs := s.strings
	c := (&charSet{r: s.r}).foldClosure(true, m)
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
	c.norm()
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
