package regex

import "sort"

// state is the matcher state for one match attempt.
type state struct {
	in    []uint16
	start int   // where the current attempt began
	caps  []int // 2 per group (group 0 included); -1 = undefined
	steps int   // backtracking budget counter
	limit int
}

type cont func(st *state, i int) bool
type matcher func(st *state, i int, k cont) bool

// ctx carries the flags that apply at a point of the pattern.
type ctx struct {
	icase, multiline, dotAll, unicode bool
	dir                               int // 1 forward, -1 backward (lookbehind)
}

func isLineTerminator(c rune) bool { return c == '\n' || c == '\r' || c == 0x2028 || c == 0x2029 }

// read returns the character at i in direction dir and the index after
// it, or ok=false at the edge of the input.
func (cx *ctx) read(in []uint16, i int) (c rune, next int, ok bool) {
	if cx.dir > 0 {
		if i >= len(in) {
			return 0, 0, false
		}
		c = rune(in[i])
		if cx.unicode && c >= 0xD800 && c <= 0xDBFF && i+1 < len(in) && in[i+1] >= 0xDC00 && in[i+1] <= 0xDFFF {
			return (c-0xD800)<<10 + rune(in[i+1]) - 0xDC00 + 0x10000, i + 2, true
		}
		return c, i + 1, true
	}
	if i <= 0 {
		return 0, 0, false
	}
	c = rune(in[i-1])
	if cx.unicode && c >= 0xDC00 && c <= 0xDFFF && i-2 >= 0 && in[i-2] >= 0xD800 && in[i-2] <= 0xDBFF {
		return (rune(in[i-2])-0xD800)<<10 + c - 0xDC00 + 0x10000, i - 2, true
	}
	return c, i - 1, true
}

func (cx *ctx) canon(c rune) rune {
	if !cx.icase {
		return c
	}
	if cx.unicode {
		return simpleFold(c)
	}
	return legacyCanon(c)
}

// charTest is a single-character matcher, used for fast loops.
type charTest func(c rune) bool

type compiler struct {
	ncap int
}

// compile turns a node into a matcher. single, when non-nil, is a test for
// one character, used to optimize simple repetition.
func (cm *compiler) compile(n *node, cx ctx) (matcher, charTest) {
	switch n.kind {
	case nEmpty:
		return func(st *state, i int, k cont) bool { return k(st, i) }, nil
	case nChar, nAny, nClass:
		test := cm.charTest(n, cx)
		if n.kind == nClass && len(n.set.strings) > 0 {
			return cm.classWithStrings(n, cx, test), nil
		}
		cxv := cx
		return func(st *state, i int, k cont) bool {
			c, next, ok := cxv.read(st.in, i)
			if !ok || !test(c) {
				return false
			}
			return k(st, next)
		}, test
	case nSeq:
		ms := make([]matcher, len(n.subs))
		ts := make([]charTest, len(n.subs))
		for j, s := range n.subs {
			ms[j], ts[j] = cm.compile(s, cx)
		}
		if cx.dir < 0 {
			for a, b := 0, len(ms)-1; a < b; a, b = a+1, b-1 {
				ms[a], ms[b] = ms[b], ms[a]
				ts[a], ts[b] = ts[b], ts[a]
			}
		}
		return seqMatcher(ms, ts, cx), nil
	case nAlt:
		ms := make([]matcher, len(n.subs))
		for j, s := range n.subs {
			ms[j], _ = cm.compile(s, cx)
		}
		return func(st *state, i int, k cont) bool {
			for _, m := range ms {
				if m(st, i, k) {
					return true
				}
			}
			return false
		}, nil
	case nGroup:
		m, single := cm.compile(n.subs[0], cx)
		if n.group == 0 {
			return m, single
		}
		g := n.group
		dir := cx.dir
		return func(st *state, i int, k cont) bool {
			return m(st, i, func(st *state, j int) bool {
				os, oe := st.caps[2*g], st.caps[2*g+1]
				if dir > 0 {
					st.caps[2*g], st.caps[2*g+1] = i, j
				} else {
					st.caps[2*g], st.caps[2*g+1] = j, i
				}
				if k(st, j) {
					return true
				}
				st.caps[2*g], st.caps[2*g+1] = os, oe
				return false
			})
		}, nil
	case nModifiers:
		c2 := cx
		if n.addFlags.IgnoreCase {
			c2.icase = true
		}
		if n.removeFlags.IgnoreCase {
			c2.icase = false
		}
		if n.addFlags.Multiline {
			c2.multiline = true
		}
		if n.removeFlags.Multiline {
			c2.multiline = false
		}
		if n.addFlags.DotAll {
			c2.dotAll = true
		}
		if n.removeFlags.DotAll {
			c2.dotAll = false
		}
		return cm.compile(n.subs[0], c2)
	case nRepeat:
		return cm.repeat(n, cx), nil
	case nStart:
		ml := cx.multiline
		return func(st *state, i int, k cont) bool {
			if i == 0 || ml && isLineTerminator(rune(st.in[i-1])) {
				return k(st, i)
			}
			return false
		}, nil
	case nEnd:
		ml := cx.multiline
		return func(st *state, i int, k cont) bool {
			if i == len(st.in) || ml && isLineTerminator(rune(st.in[i])) {
				return k(st, i)
			}
			return false
		}, nil
	case nWordB, nNotWordB:
		want := n.kind == nWordB
		cxv := cx
		return func(st *state, i int, k cont) bool {
			a := i > 0 && cxv.isWordChar(rune(st.in[i-1]))
			b := i < len(st.in) && cxv.isWordChar(rune(st.in[i]))
			if (a != b) == want {
				return k(st, i)
			}
			return false
		}, nil
	case nLook:
		c2 := cx
		c2.dir = 1
		if !n.ahead {
			c2.dir = -1
		}
		m, _ := cm.compile(n.subs[0], c2)
		neg := n.negate
		accept := func(st *state, i int) bool { return true }
		return func(st *state, i int, k cont) bool {
			saved := append([]int(nil), st.caps...)
			r := m(st, i, accept)
			if neg {
				copy(st.caps, saved)
				if r {
					return false
				}
				return k(st, i)
			}
			if !r {
				return false
			}
			if k(st, i) {
				return true
			}
			copy(st.caps, saved)
			return false
		}, nil
	case nBackref:
		return cm.backref(n, cx), nil
	}
	panic("regex: unknown node")
}

func seqMatcher(ms []matcher, ts []charTest, cx ctx) matcher {
	switch len(ms) {
	case 0:
		return func(st *state, i int, k cont) bool { return k(st, i) }
	case 1:
		return ms[0]
	}
	rest := seqMatcher(ms[1:], ts[1:], cx)
	if test := ts[0]; test != nil {
		// A single character needs no continuation closure.
		return func(st *state, i int, k cont) bool {
			c, next, ok := cx.read(st.in, i)
			if !ok || !test(c) {
				return false
			}
			return rest(st, next, k)
		}
	}
	first := ms[0]
	return func(st *state, i int, k cont) bool {
		return first(st, i, func(st *state, j int) bool { return rest(st, j, k) })
	}
}

func (cx *ctx) isWordChar(c rune) bool {
	basic := func(c rune) bool {
		return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
	}
	if basic(c) {
		return true
	}
	// With u (or v) and i, characters that fold into the basic set count.
	return cx.unicode && cx.icase && (c == 0x017F || c == 0x212A)
}

func (cm *compiler) charTest(n *node, cx ctx) charTest {
	switch n.kind {
	case nChar:
		want := n.c
		if !cx.icase {
			return func(c rune) bool { return c == want }
		}
		cw := cx.canon(want)
		cxv := cx
		return func(c rune) bool { return c == want || cxv.canon(c) == cw }
	case nAny:
		if cx.dotAll {
			return func(c rune) bool { return true }
		}
		return func(c rune) bool { return !isLineTerminator(c) }
	}
	set, invert := n.set, n.invert
	if cx.icase && cx.unicode && len(set.r) > 0 && !invert {
		// Fold the set once so a single lookup suffices for most input.
		set = set.foldClosure(true)
		return func(c rune) bool { return set.contains(c) }
	}
	if !cx.icase {
		return func(c rune) bool { return set.contains(c) != invert }
	}
	u := cx.unicode
	return func(c rune) bool {
		found := set.contains(c)
		if !found {
			for _, e := range equivalents(c, u) {
				if set.contains(e) {
					found = true
					break
				}
			}
		}
		return found != invert
	}
}

// classWithStrings matches a v-mode class that contains strings: the
// longest strings are tried first, then single characters, then the empty
// string. Strings are indexed by their first character in match direction.
func (cm *compiler) classWithStrings(n *node, cx ctx, single charTest) matcher {
	cxv := cx
	byFirst := map[rune][][]rune{}
	hasEmpty := false
	for _, s := range n.set.strings {
		if len(s) == 0 {
			hasEmpty = true
			continue
		}
		seq := s
		if cxv.dir < 0 {
			seq = make([]rune, len(s))
			for x := range s {
				seq[x] = s[len(s)-1-x]
			}
		}
		f := cxv.canon(seq[0])
		byFirst[f] = append(byFirst[f], seq)
	}
	for _, l := range byFirst {
		sort.SliceStable(l, func(a, b int) bool { return len(l[a]) > len(l[b]) })
	}
	return func(st *state, i int, k cont) bool {
		c, next, ok := cxv.read(st.in, i)
		if ok {
			for _, seq := range byFirst[cxv.canon(c)] {
				j := next
				matched := true
				for _, want := range seq[1:] {
					c2, n2, more := cxv.read(st.in, j)
					if !more || cxv.canon(c2) != cxv.canon(want) {
						matched = false
						break
					}
					j = n2
				}
				if matched && k(st, j) {
					return true
				}
			}
			if single(c) && k(st, next) {
				return true
			}
		}
		return hasEmpty && k(st, i)
	}
}

func (cm *compiler) backref(n *node, cx ctx) matcher {
	refs := n.refs
	cxv := cx
	return func(st *state, i int, k cont) bool {
		s, e := -1, -1
		for _, g := range refs {
			if st.caps[2*g] >= 0 {
				s, e = st.caps[2*g], st.caps[2*g+1]
				break
			}
		}
		if s < 0 {
			return k(st, i)
		}
		ln := e - s
		var from int
		if cxv.dir > 0 {
			if i+ln > len(st.in) {
				return false
			}
			from = i
		} else {
			if i-ln < 0 {
				return false
			}
			from = i - ln
		}
		for x := 0; x < ln; x++ {
			a, b := rune(st.in[s+x]), rune(st.in[from+x])
			if a != b && (!cxv.icase || cxv.canon(a) != cxv.canon(b)) {
				return false
			}
		}
		if cxv.dir > 0 {
			return k(st, i+ln)
		}
		return k(st, i-ln)
	}
}

func (cm *compiler) repeat(n *node, cx ctx) matcher {
	m, single := cm.compile(n.subs[0], cx)
	min, max, greedy := n.min, n.max, n.greedy
	pi, pc := n.parenIndex, n.parenCount
	if single != nil && pc == 0 {
		return repeatSingle(single, cx, min, max, greedy)
	}
	var rep func(st *state, i int, k cont, min, max int) bool
	rep = func(st *state, i int, k cont, min, max int) bool {
		if max == 0 {
			return k(st, i)
		}
		st.steps++
		if st.limit > 0 && st.steps > st.limit {
			panic(errBacktrackLimit)
		}
		d := func(st *state, y int) bool {
			if min == 0 && y == i {
				return false
			}
			m2, x2 := min, max
			if m2 > 0 {
				m2--
			}
			if x2 > 0 {
				x2--
			}
			return rep(st, y, k, m2, x2)
		}
		var saved []int
		if pc > 0 {
			saved = append(saved, st.caps[2*(pi+1):2*(pi+pc+1)]...)
		}
		clear := func() {
			for x := 2 * (pi + 1); x < 2*(pi+pc+1); x++ {
				st.caps[x] = -1
			}
		}
		restore := func() {
			if pc > 0 {
				copy(st.caps[2*(pi+1):], saved)
			}
		}
		if min != 0 {
			clear()
			if m(st, i, d) {
				return true
			}
			restore()
			return false
		}
		if !greedy {
			if k(st, i) {
				return true
			}
			clear()
			if m(st, i, d) {
				return true
			}
			restore()
			return false
		}
		clear()
		if m(st, i, d) {
			return true
		}
		restore()
		return k(st, i)
	}
	return func(st *state, i int, k cont) bool { return rep(st, i, k, min, max) }
}

// repeatSingle repeats a one-character test without recursion per
// iteration.
func repeatSingle(test charTest, cx ctx, min, max int, greedy bool) matcher {
	return func(st *state, i int, k cont) bool {
		// positions[n] is the index after n matches.
		var stack [32]int
		pos := append(stack[:0], i)
		j := i
		for max < 0 || len(pos)-1 < max {
			if !greedy && len(pos)-1 >= min {
				if k(st, j) {
					return true
				}
			}
			c, next, ok := cx.read(st.in, j)
			if !ok || !test(c) {
				break
			}
			j = next
			pos = append(pos, j)
		}
		if len(pos)-1 < min {
			return false
		}
		if !greedy {
			if max >= 0 && len(pos)-1 == max {
				return k(st, j)
			}
			return false
		}
		for n := len(pos) - 1; n >= min; n-- {
			st.steps++
			if st.limit > 0 && st.steps > st.limit {
				panic(errBacktrackLimit)
			}
			if k(st, pos[n]) {
				return true
			}
		}
		return false
	}
}
