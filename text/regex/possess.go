package regex

import "sort"

// Automatic possessification, as Oniguruma does: a greedy loop over one
// character class that is followed by something that cannot begin with
// a character of that class never needs to give characters back, since
// every shorter count leaves a character there that what follows cannot
// start with. Such loops are compiled without backtrack entries. This
// turns patterns like [a-z]*(?=\s*=) from quadratic into linear work per
// start position.

// modCtx returns the context inside a modifiers group.
func modCtx(n *node, cx ctx) ctx {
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
	if n.addFlags.Multiline {
		c2.multiline = true
	}
	if n.removeFlags.Multiline {
		c2.multiline = false
	}
	return c2
}

// endOfMatch is the follow set at the end of the pattern or of a
// lookaround or atomic body: anything may follow, including nothing.
var endOfMatch = firstInfo{any: true, nullable: true}

// then combines the first set of a node with the follow set after it.
func then(fi, follow firstInfo) firstInfo {
	if fi.any {
		return firstInfo{any: true, nullable: fi.nullable && follow.nullable}
	}
	if !fi.nullable {
		return fi
	}
	if follow.any || tooWide(fi.set) || tooWide(follow.set) {
		return firstInfo{any: true, nullable: follow.nullable}
	}
	if fi.set.subsetOf(follow.set) {
		// The union is follow itself: share it instead of copying up to
		// maxFirstRanges ranges per nullable item, as (?:a*)?(?:a*)?...
		// in front of a wide follow set did (review of #57).
		return firstInfo{set: follow.set, nullable: follow.nullable}
	}
	s := fi.set.clone()
	s.addSet(follow.set)
	if tooWide(s) {
		return firstInfo{any: true, nullable: follow.nullable}
	}
	return firstInfo{set: s, nullable: follow.nullable}
}

// loopFollow is the follow set after a loop body that may run again:
// the body's first set or the loop's follow. Like then, it shares
// follow's set when the body's first set is already in it, so nullable
// loops in front of a wide follow set do not copy it each (review of
// #57).
func loopFollow(fi, follow firstInfo) firstInfo {
	if fi.any || follow.any || tooWide(fi.set) || tooWide(follow.set) {
		return firstInfo{any: true, nullable: follow.nullable}
	}
	if fi.set.subsetOf(follow.set) {
		return follow
	}
	s := follow.set.clone()
	s.addSet(fi.set)
	if tooWide(s) {
		return firstInfo{any: true, nullable: follow.nullable}
	}
	return firstInfo{set: s, nullable: follow.nullable}
}

// possessify marks loops that can be possessive. follow describes what
// may come after n; depth bounds the recursion like the other passes.
func possessify(n *node, cx ctx, follow firstInfo, depth int) {
	if depth > maxNesting {
		return
	}
	switch n.kind {
	case nSeq:
		// follow grows from the right as nullable items are passed. Once
		// it is a copy of its own (owned) it grows in place: a copy per
		// item made X?Y?Z?... quadratic (security R8). Nothing keeps a
		// follow set after the call it was passed to returns.
		owned := false
		for i := len(n.subs) - 1; i >= 0; i-- {
			possessify(n.subs[i], cx, follow, depth+1)
			fi := firstOf(n.subs[i], cx)
			if owned && !fi.any && fi.nullable && !follow.any {
				if fi.set.subsetOf(follow.set) {
					continue
				}
				follow.set.addSet(fi.set)
				// Keep it normalized: then reads it for every nullable
				// child below, and a dirty set full of duplicates made
				// that 2.6 times slower (review of #57).
				follow.set.norm()
				if tooWide(follow.set) {
					follow, owned = firstInfo{any: true, nullable: follow.nullable}, false
				}
				continue
			}
			next := then(fi, follow)
			// then copies exactly when it returns a union that is neither
			// of its arguments' sets.
			owned = !next.any && fi.nullable && !follow.any && next.set != follow.set
			follow = next
		}
	case nAlt:
		for _, s := range n.subs {
			possessify(s, cx, follow, depth+1)
		}
	case nGroup:
		possessify(n.subs[0], cx, follow, depth+1)
	case nModifiers:
		possessify(n.subs[0], modCtx(n, cx), follow, depth+1)
	case nAtomic:
		possessify(n.subs[0], cx, endOfMatch, depth+1)
	case nLook:
		// Lookbehind bodies run backwards; leave them alone.
		if n.ahead {
			possessify(n.subs[0], cx, endOfMatch, depth+1)
		}
	case nRepeat:
		body := n.subs[0]
		if n.greedy && n.parenCount == 0 && isSingle(body) && n.max != n.min &&
			!follow.any && !follow.nullable {
			bf := firstOf(body, cx)
			if !bf.any && !bf.nullable && !bf.set.intersects(follow.set) {
				n.possessive = true
				return
			}
		}
		// After the body comes another iteration or what follows the
		// loop: then(first(body), follow) dropped the loop's own follow
		// for a non-nullable body (#263).
		inner := follow
		if n.max != 1 {
			inner = loopFollow(firstOf(body, cx), follow)
		}
		possessify(body, cx, inner, depth+1)
	}
}

// subsetOf reports whether every member of s is in o. Strings are not
// compared: a set with strings is reported as not a subset.
func (s *charSet) subsetOf(o *charSet) bool {
	if len(s.strings) > 0 || s.mayStr && !o.mayStr {
		return false
	}
	s.norm()
	o.norm()
	j := 0
	for _, a := range s.r {
		j += sort.Search(len(o.r)-j, func(i int) bool { return o.r[j+i][1] >= a[0] })
		if j == len(o.r) || o.r[j][0] > a[0] || o.r[j][1] < a[1] {
			return false
		}
	}
	return true
}

// intersects reports whether two sets share a code point.
func (s *charSet) intersects(o *charSet) bool {
	s.norm()
	o.norm()
	i, j := 0, 0
	for i < len(s.r) && j < len(o.r) {
		a, b := s.r[i], o.r[j]
		if a[1] < b[0] {
			i++
		} else if b[1] < a[0] {
			j++
		} else {
			return true
		}
	}
	return false
}

// leadLoop finds an unbounded possessive loop the pattern starts with,
// alone (C+) or after one character of a subset of its class (C1 C2*
// with C1 in C2); a bounded loop (C{1,2}) started later can end
// elsewhere, so it does not qualify (#262). Before it there may be group openings, zero-width assertions and
// optional single characters outside the loop's class (#? in
// #?[a-z][a-z0-9]*). When an attempt from s fails after that loop ran
// to e, every attempt from s+1 to e-1 can only enter the loop inside
// the same run of class characters, so it runs to the same e, and what
// follows fails the same way: nothing after the loop can see where the
// match started, unless a backreference reads the loop's text. So the
// search can go on from e.
func leadLoop(n *node, cx ctx) *node {
	if hasBackref(n, 0) {
		return nil
	}
	var pre []*charSet
	loop := findLead(n, cx, &pre, 0)
	if loop == nil {
		return nil
	}
	lf := firstOf(loop.subs[0], cx)
	if lf.any {
		return nil
	}
	for _, p := range pre {
		if p.intersects(lf.set) {
			return nil
		}
	}
	return loop
}

// findLead walks the start of the pattern for leadLoop, collecting the
// classes of optional characters before the loop in pre.
func findLead(n *node, cx ctx, pre *[]*charSet, depth int) *node {
	if depth > maxNesting {
		return nil
	}
	switch n.kind {
	case nGroup:
		return findLead(n.subs[0], cx, pre, depth+1)
	case nRepeat:
		if n.possessive && n.min >= 1 && n.max == -1 {
			return n
		}
		return nil
	case nSeq:
		for i, sub := range n.subs {
			switch {
			case isZeroWidth(sub):
				continue
			case sub.kind == nRepeat && sub.min == 0 && sub.max == 1 && sub.parenCount == 0 && isSingle(sub.subs[0]):
				fi := firstOf(sub.subs[0], cx)
				if fi.any {
					return nil
				}
				*pre = append(*pre, fi.set)
				continue
			case i+1 < len(n.subs) && isSingle(sub) && n.subs[i+1].kind == nRepeat && n.subs[i+1].possessive && n.subs[i+1].max == -1:
				a, b := firstOf(sub, cx), firstOf(n.subs[i+1].subs[0], cx)
				if !a.any && !b.any && !a.set.intersects(b.set.complement()) {
					return n.subs[i+1]
				}
				return nil
			}
			return findLead(sub, cx, pre, depth+1)
		}
	}
	return nil
}

// isZeroWidth reports assertions that consume nothing.
func isZeroWidth(n *node) bool {
	switch n.kind {
	case nStart, nEnd, nWordB, nNotWordB, nLook, nSearchStart, nBOS, nEOS, nEmpty:
		return true
	}
	return false
}

func hasBackref(n *node, depth int) bool {
	if n.kind == nBackref || n.kind == nCall || depth > maxNesting {
		return true
	}
	for _, s := range n.subs {
		if hasBackref(s, depth+1) {
			return true
		}
	}
	return false
}

// unionFirst is the first set of "a or b".
func unionFirst(a, b firstInfo) firstInfo {
	if a.any || b.any || tooWide(a.set) || tooWide(b.set) {
		return firstInfo{any: true}
	}
	s := a.set.clone()
	s.addSet(b.set)
	if tooWide(s) {
		return firstInfo{any: true}
	}
	return firstInfo{set: s, nullable: a.nullable || b.nullable}
}
