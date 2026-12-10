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
// before adding to it.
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
		lt := &charSet{r: [][2]rune{{'\n', '\n'}, {'\r', '\r'}, {0x2028, 0x2029}}}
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
		acc := firstInfo{set: &charSet{}, nullable: true}
		for _, s := range n.subs {
			fi := firstOf(s, cx)
			if fi.any {
				return firstInfo{any: true}
			}
			acc.set = acc.set.clone()
			acc.set.addSet(fi.set)
			if !fi.nullable {
				acc.nullable = false
				break
			}
		}
		return acc
	case nAlt:
		acc := firstInfo{set: &charSet{}}
		for _, s := range n.subs {
			fi := firstOf(s, cx)
			if fi.any {
				return firstInfo{any: true}
			}
			acc.set = acc.set.clone()
			acc.set.addSet(fi.set)
			acc.nullable = acc.nullable || fi.nullable
		}
		return acc
	}
	return firstInfo{any: true}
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
