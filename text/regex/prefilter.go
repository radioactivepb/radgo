package regex

// firstSet computes a conservative set of characters that can begin a
// match. any reports that no useful set exists; nullable that the node can
// match the empty string, so what follows it can also begin the match.
type firstInfo struct {
	set      *charSet
	any      bool
	nullable bool
}

// firstOf returns the first set of n. While compiling (cx.memo set) the
// result is kept per node and context, because the passes over the tree
// (possessify, the alternation guards, leadLoop, the prefilter) ask for
// the first set of every node, and each answer walks the whole subtree:
// without the memo a right-nested alternation 1900 deep took 1.5 s and
// 733 MB (security R7). The set returned may be shared: callers clone it
// before adding to it (firstAcc does).
func firstOf(n *node, cx ctx) firstInfo {
	if cx.memo == nil {
		return firstOfNode(n, cx)
	}
	k := firstKey{n: n, icase: cx.icase, dotAll: cx.dotAll}
	if fi, ok := cx.memo.firsts[k]; ok {
		return fi
	}
	fi := firstOfNode(n, cx)
	if cx.memo.firsts == nil {
		cx.memo.firsts = map[firstKey]firstInfo{}
	}
	cx.memo.firsts[k] = fi
	return fi
}

// firstKey names a node and the parts of the context its first set
// depends on (unicode and onig are the same for a whole pattern).
type firstKey struct {
	n             *node
	icase, dotAll bool
}

func firstOfNode(n *node, cx ctx) firstInfo {
	switch n.kind {
	case nLook:
		// A lookahead that must see a character constrains the
		// character at its position, though it does not consume it.
		if n.ahead && !n.negate {
			if fi := firstOf(n.subs[0], cx); !fi.any && !fi.nullable {
				return fi
			}
		}
		return firstInfo{set: &charSet{}, nullable: true}
	case nEmpty, nStart, nEnd, nWordB, nNotWordB, nSearchStart, nBOS, nEOS:
		return firstInfo{set: &charSet{}, nullable: true}
	case nBackref:
		return firstInfo{any: true, nullable: true}
	case nChar:
		s := &charSet{}
		s.add(n.c)
		if cx.icase {
			// The same set foldClosure builds, without walking the whole
			// fold table for every character of the pattern.
			for _, e := range equivalents(n.c, cx.unicode) {
				s.add(e)
			}
		}
		return firstInfo{set: s}
	case nAny:
		if cx.dotAll {
			return firstInfo{any: true}
		}
		// The same characters charTest leaves out for '.': ECMAScript's
		// line terminators, but only '\n' in Oniguruma mode. With the
		// ECMAScript set there, the prefilter, the alternation guards
		// and automatic possessification dropped matches of '.' on \r,
		// U+2028 and U+2029 (#437).
		lt := &charSet{r: [][2]rune{{'\n', '\n'}, {'\r', '\r'}, {0x2028, 0x2029}}}
		if cx.onig {
			lt = &charSet{r: [][2]rune{{'\n', '\n'}}}
		}
		return firstInfo{set: lt.complement()}
	case nClass:
		if n.invert {
			if cx.icase {
				return firstInfo{any: true}
			}
			return firstInfo{set: n.set.complement()}
		}
		n.set.norm()
		s := &charSet{r: n.set.r}
		fi := firstInfo{}
		cloned := false
		for _, str := range n.set.strings {
			if len(str) == 0 {
				fi.nullable = true
				continue
			}
			if !cloned {
				// One copy for all strings, not one per string (quadratic).
				s, cloned = s.clone(), true
			}
			s.add(str[0])
		}
		fi.set = icaseClose(s, cx)
		return fi
	case nGroup, nAtomic:
		return firstOf(n.subs[0], cx)
	case nModifiers:
		c2 := cx
		if n.addFlags.IgnoreCase {
			c2.icase = true
		}
		if n.removeFlags.IgnoreCase {
			c2.icase = false
		}
		if n.addFlags.DotAll {
			c2.dotAll = true
		}
		if n.removeFlags.DotAll {
			c2.dotAll = false
		}
		return firstOf(n.subs[0], c2)
	case nRepeat:
		if n.max == 0 {
			return firstInfo{set: &charSet{}, nullable: true}
		}
		fi := firstOf(n.subs[0], cx)
		if n.min == 0 {
			fi.nullable = true
		}
		return fi
	case nSeq:
		var acc firstAcc
		for _, s := range n.subs {
			fi := firstOf(s, cx)
			if fi.any || !acc.add(fi.set) {
				return firstInfo{any: true}
			}
			if !fi.nullable {
				return firstInfo{set: acc.result()}
			}
		}
		return firstInfo{set: acc.result(), nullable: true}
	case nAlt:
		var acc firstAcc
		nullable := false
		for _, s := range n.subs {
			fi := firstOf(s, cx)
			if fi.any || !acc.add(fi.set) {
				return firstInfo{any: true}
			}
			nullable = nullable || fi.nullable
		}
		return firstInfo{set: acc.result(), nullable: nullable}
	}
	return firstInfo{any: true}
}

// maxFirstRanges bounds the ranges in a first set built from the parts of
// a sequence or alternation, or from a node and what follows it. A wider
// set is reported as any, which every user of first sets treats as "no
// information": no prefilter, no guard, no possessive loop. Those are
// only optimizations, so matching is the same; the bound keeps compiling
// linear in the pattern when sets are copied per nesting level (security
// R8). Ordinary sets are far below it: \p{L} has about 650 ranges.
const maxFirstRanges = 4096

// tooWide reports whether s holds more than about maxFirstRanges ranges,
// without normalizing it: appended keeps r within 2*clean+16 entries, so
// a wide set is caught by the time r holds about twice the bound.
func tooWide(s *charSet) bool {
	if s.dirty {
		return s.clean > maxFirstRanges || len(s.r) > 2*maxFirstRanges+16
	}
	return len(s.r) > maxFirstRanges
}

// firstAcc accumulates the union of first sets. The sets it is given may
// be shared (firstOf memoizes them), so it keeps the first one as it is
// and copies only when a second one with members is added; from then on
// it adds in place. Copying the growing union once per part made
// compiling quadratic in the width of a sequence or alternation (security
// R8: 100,000 optional distinct characters took 70 s and 77 GiB).
type firstAcc struct {
	set   *charSet
	owned bool
}

// add adds o to the union. It reports false when a union it had to build
// is too wide (see maxFirstRanges); one set alone, such as a large class,
// is kept as it is, since that costs no copy.
func (a *firstAcc) add(o *charSet) bool {
	switch {
	case a.set == nil || !a.owned && len(a.set.r) == 0 && len(a.set.strings) == 0:
		a.set = o
		return true
	case len(o.r) == 0 && len(o.strings) == 0:
		return true
	}
	if !a.owned {
		a.set, a.owned = a.set.clone(), true
	}
	a.set.addSet(o)
	return !tooWide(a.set)
}

// result returns the union; it may be one of the sets added.
func (a *firstAcc) result() *charSet {
	if a.set == nil {
		return &charSet{}
	}
	return a.set
}

func icaseClose(s *charSet, cx ctx) *charSet {
	if !cx.icase {
		return s
	}
	return s.foldClosure(cx.unicode, cx.memo)
}

// prefilter skips start positions whose first character cannot begin a
// match.
type prefilter struct {
	ascii   [128]bool
	rest    *charSet
	unicode bool
}

func newPrefilter(n *node, cx ctx) *prefilter {
	fi := firstOf(n, cx)
	if fi.any || fi.nullable {
		return nil
	}
	fi.set.norm() // matching must only read it
	pf := &prefilter{rest: fi.set, unicode: cx.unicode}
	for c := rune(0); c < 128; c++ {
		pf.ascii[c] = fi.set.contains(c)
	}
	return pf
}

// next returns the first position at or after i where a match may start,
// or len(in)+1 if there is none.
func (pf *prefilter) next(in []uint16, i int) int {
	cx := ctx{unicode: pf.unicode, dir: 1}
	for i < len(in) {
		u := in[i]
		if u < 128 {
			if pf.ascii[u] {
				return i
			}
			i++
			continue
		}
		c, _, _ := cx.read(in, i)
		if pf.rest.contains(c) {
			return i
		}
		i = advance(in, i, pf.unicode)
	}
	return len(in) + 1
}

// startsAtSearchStart reports whether every match of n asserts \G at the
// position the match starts at, before it consumes anything. It is
// conservative: false when unsure (a repeat, a back reference, nesting
// more than 100 deep).
func startsAtSearchStart(n *node, depth int) bool {
	if depth > 100 {
		return false
	}
	switch n.kind {
	case nSearchStart:
		return true
	case nGroup, nAtomic, nModifiers:
		return len(n.subs) == 1 && startsAtSearchStart(n.subs[0], depth+1)
	case nAlt:
		for _, sub := range n.subs {
			if !startsAtSearchStart(sub, depth+1) {
				return false
			}
		}
		return len(n.subs) > 0
	case nSeq:
		for _, sub := range n.subs {
			switch sub.kind {
			case nLook, nStart, nEnd, nWordB, nNotWordB, nBOS, nEOS, nEmpty:
				// Zero-width: the next node is still at the match start.
				continue
			}
			return startsAtSearchStart(sub, depth+1)
		}
	}
	return false
}
