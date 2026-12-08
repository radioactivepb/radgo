package regex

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
	if follow.any {
		return firstInfo{any: true, nullable: follow.nullable}
	}
	s := fi.set.clone()
	s.addSet(follow.set)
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
		for i := len(n.subs) - 1; i >= 0; i-- {
			possessify(n.subs[i], cx, follow, depth+1)
			follow = then(firstOf(n.subs[i], cx), follow)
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
		inner := then(firstOf(body, cx), follow)
		possessify(body, cx, inner, depth+1)
	}
}

// intersects reports whether two sets share a code point.
func (s *charSet) intersects(o *charSet) bool {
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

// leadLoop finds a possessive loop the pattern starts with, alone (C+)
// or after one character of a subset of its class (C1 C2* with C1 in
// C2), with only group openings before it. When an attempt from s fails
// after that loop ran to e, attempts from s+1 to e-1 run the same loop to
// the same e and fail the same way (nothing after the loop can see where
// the match started, unless a backreference reads the loop's text), so
// the search can go on from e.
func leadLoop(n *node, cx ctx) *node {
	if hasBackref(n, 0) {
		return nil
	}
	for {
		switch n.kind {
		case nGroup:
			n = n.subs[0]
			continue
		case nRepeat:
			if n.possessive && n.min >= 1 {
				return n
			}
			return nil
		case nSeq:
			if len(n.subs) == 0 {
				return nil
			}
			if len(n.subs) >= 2 && isSingle(n.subs[0]) && n.subs[1].kind == nRepeat && n.subs[1].possessive {
				a, b := firstOf(n.subs[0], cx), firstOf(n.subs[1].subs[0], cx)
				if !a.any && !b.any && !a.set.intersects(b.set.complement()) {
					return n.subs[1]
				}
				return nil
			}
			n = n.subs[0]
			continue
		}
		return nil
	}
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
	if a.any || b.any {
		return firstInfo{any: true}
	}
	s := a.set.clone()
	s.addSet(b.set)
	return firstInfo{set: s, nullable: a.nullable || b.nullable}
}
